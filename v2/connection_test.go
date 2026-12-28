package acp_test

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	acp "github.com/gfx-labs/go-acp"
	"github.com/gfx-labs/go-acp/acptest"
)

// The tests run in synctest bubbles so that a message that never arrives
// fails the test as a deadlock at once, instead of hanging until the timeout.

func TestPromptTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag, cl := &agent{}, &client{}
		agentConn, clientConn := connect(t, ag, cl)

		var mu sync.Mutex
		var seen []string
		record := func(s string) {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, s)
		}

		cl.sessionUpdate = func(_ context.Context, n acp.SessionNotification) error {
			record("update " + n.Update.AgentMessageChunk.Content.Text.Text)
			return nil
		}
		cl.readTextFile = func(_ context.Context, p acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
			record("read " + p.Path)
			return acp.ReadTextFileResponse{Content: "body"}, nil
		}
		ag.prompt = func(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
			for _, text := range []string{"one", "two"} {
				if err := agentConn.SessionUpdate(ctx, agentMessage(p.SessionId, text)); err != nil {
					return acp.PromptResponse{}, err
				}
			}
			// The client's answer arrives while this request is still being
			// handled, so requests must not be handled on the goroutine that
			// delivers responses.
			file, err := agentConn.ReadTextFile(ctx, acp.ReadTextFileRequest{SessionId: p.SessionId, Path: "/a.txt"})
			if err != nil {
				return acp.PromptResponse{}, err
			}
			if err := agentConn.SessionUpdate(ctx, agentMessage(p.SessionId, file.Content)); err != nil {
				return acp.PromptResponse{}, err
			}
			return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
		}

		resp, err := clientConn.Prompt(t.Context(), acp.PromptRequest{SessionId: "s", Prompt: []acp.ContentBlock{textBlock("hi")}})
		require.NoError(t, err)
		require.Equal(t, acp.StopReasonEndTurn, resp.StopReason)

		// Every update was delivered, in order, before Prompt returned.
		mu.Lock()
		defer mu.Unlock()
		require.Equal(t, []string{"update one", "update two", "read /a.txt", "update body"}, seen)
	})
}

func TestEmptyRequiredStringIsAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag, cl := &agent{}, &client{}
		agentConn, clientConn := connect(t, ag, cl)

		// Truncating a file sends content "". The schema requires the field
		// to be present, not to be non-empty.
		written := make(chan acp.WriteTextFileRequest, 1)
		cl.writeTextFile = func(_ context.Context, p acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error) {
			written <- p
			return acp.WriteTextFileResponse{}, nil
		}
		ag.prompt = func(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
			_, err := agentConn.WriteTextFile(ctx, acp.WriteTextFileRequest{SessionId: p.SessionId, Path: "/a.txt", Content: ""})
			return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, err
		}

		_, err := clientConn.Prompt(t.Context(), acp.PromptRequest{SessionId: "s", Prompt: []acp.ContentBlock{}})
		require.NoError(t, err)
		require.Equal(t, acp.WriteTextFileRequest{SessionId: "s", Path: "/a.txt", Content: ""}, <-written)
	})
}

func TestClientHandlesParamsThatFailValidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag, cl := &agent{}, &client{}
		agentConn, clientConn := connect(t, ag, cl)

		// The client talks to agents it does not control, so an update with
		// an empty session ID still reaches the handler.
		updates := make(chan acp.SessionNotification, 1)
		cl.sessionUpdate = func(_ context.Context, n acp.SessionNotification) error {
			updates <- n
			return nil
		}
		ag.prompt = func(ctx context.Context, _ acp.PromptRequest) (acp.PromptResponse, error) {
			err := agentConn.SessionUpdate(ctx, agentMessage("", "hi"))
			return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, err
		}

		_, err := clientConn.Prompt(t.Context(), acp.PromptRequest{SessionId: "s", Prompt: []acp.ContentBlock{}})
		require.NoError(t, err)
		n := <-updates
		require.Empty(t, n.SessionId)
		require.Equal(t, "hi", n.Update.AgentMessageChunk.Content.Text.Text)
	})
}

func TestMessageLargerThanScannerLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag := &agent{}
		_, clientConn := connect(t, ag, &client{})

		// bufio.Scanner refuses lines over this size by default. Prompts with
		// inline files are routinely larger.
		text := strings.Repeat("x", 2*bufio.MaxScanTokenSize)
		got := make(chan string, 1)
		ag.prompt = func(_ context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
			got <- p.Prompt[0].Text.Text
			return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
		}

		_, err := clientConn.Prompt(t.Context(), acp.PromptRequest{SessionId: "s", Prompt: []acp.ContentBlock{textBlock(text)}})
		require.NoError(t, err)
		require.Equal(t, text, <-got)
	})
}

func TestMessageOverSizeLimitEndsServe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const limit = 1 << 10
		cancelled := make(chan acp.SessionId, 1)
		ag := &agent{cancel: func(_ context.Context, p acp.CancelNotification) error {
			cancelled <- p.SessionId
			return nil
		}}
		in, toAgent := io.Pipe()
		conn := acp.NewAgentSideConnection(ag, io.Discard, in, nil, acp.WithMaxMessageSize(limit))
		served := make(chan error, 1)
		go func() { served <- conn.Serve(t.Context()) }()

		// A message of exactly the limit is handled, and one byte more ends
		// Serve. The line endings do not count.
		const line = `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":""}}`
		cancel := func(size int) string {
			return strings.Replace(line, `""`, `"`+strings.Repeat("s", size-len(line))+`"`, 1)
		}
		go func() { _, _ = io.WriteString(toAgent, initLine+"\n"+cancel(limit)+"\r\n"+cancel(limit+1)+"\n") }()

		require.Len(t, <-cancelled, limit-len(line))
		require.ErrorIs(t, <-served, acp.ErrMessageTooLarge)
		require.NoError(t, in.Close())
	})
}

func TestSourceCodeIsNotEscapedOnTheWire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		agentConn, w := serveAgent(t, &agent{})

		// The text is inside a union (the update and its content block),
		// which is encoded by generated code rather than the connection.
		const code = "if a<b && c>d {}"
		sent := make(chan error, 1)
		go func() { sent <- agentConn.SessionUpdate(t.Context(), agentMessage("s", code)) }()
		require.Contains(t, string(w.Recv().Params), code)
		require.NoError(t, <-sent)
	})
}

func TestErrorObjectReachesCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag, cl := &agent{}, &client{}
		agentConn, clientConn := connect(t, ag, cl)

		cl.readTextFile = func(context.Context, acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
			return acp.ReadTextFileResponse{}, acp.NewResourceNotFound(map[string]any{"path": "/missing"})
		}
		ag.prompt = func(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
			_, err := agentConn.ReadTextFile(ctx, acp.ReadTextFileRequest{SessionId: p.SessionId, Path: "/missing"})
			return acp.PromptResponse{}, err
		}

		// The client's error travels to the agent, which returns it, and it
		// travels back to the client unchanged.
		_, err := clientConn.Prompt(t.Context(), acp.PromptRequest{SessionId: "s", Prompt: []acp.ContentBlock{}})
		var rerr *acp.RequestError
		require.ErrorAs(t, err, &rerr)
		require.Equal(t, acp.NewResourceNotFound(nil).Code, rerr.Code)
		require.JSONEq(t, `{"path":"/missing"}`, string(rerr.Data))
	})
}

func TestUnreadableResponseEndsTheCall(t *testing.T) {
	for name, member := range map[string]string{
		"code is not an integer":      `"error":{"code":1.5,"message":"m"}`,
		"same name twice in an error": `"error":{"code":-1,"message":"m","data":{"a":1,"a":2}}`,
		"same name twice in a result": `"result":{"content":"a","content":"b"}`,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				agentConn, w := serveAgent(t, &agent{})
				got := make(chan error, 1)
				go func() {
					_, err := agentConn.ReadTextFile(t.Context(), acp.ReadTextFileRequest{SessionId: "s", Path: "/a"})
					got <- err
				}()
				id := w.Recv().ID
				w.Send(`{"jsonrpc":"2.0","id":` + string(id) + `,` + member + `}`)
				require.Error(t, <-got)
				w.Close()
			})
		})
	}
}

func TestCallerCancellationReachesHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag := &agent{}
		_, clientConn := connect(t, ag, &client{})

		started, stopped := make(chan struct{}), make(chan struct{})
		ag.prompt = func(ctx context.Context, _ acp.PromptRequest) (acp.PromptResponse, error) {
			close(started)
			<-ctx.Done()
			close(stopped)
			return acp.PromptResponse{}, ctx.Err()
		}
		// The generated client also sends session/cancel when a prompt's
		// context ends.
		ag.cancel = func(context.Context, acp.CancelNotification) error { return nil }

		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			<-started
			cancel()
		}()
		_, err := clientConn.Prompt(ctx, acp.PromptRequest{SessionId: "s", Prompt: []acp.ContentBlock{}})
		require.ErrorIs(t, err, context.Canceled)
		<-stopped
	})
}

func TestCancelRequestNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag := &agent{}
		_, w := serveAgent(t, ag)

		started := make(chan struct{})
		ag.prompt = func(ctx context.Context, _ acp.PromptRequest) (acp.PromptResponse, error) {
			close(started)
			<-ctx.Done()
			return acp.PromptResponse{}, ctx.Err()
		}

		w.Send(`{"jsonrpc":"2.0","id":"p-1","method":"session/prompt","params":{"sessionId":"s","prompt":[]}}`)
		<-started
		w.Send(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":"p-1"}}`)

		got := w.Recv()
		require.JSONEq(t, `"p-1"`, string(got.ID))
		require.NotNil(t, got.Error)
		require.Equal(t, acp.NewRequestCancelled(nil).Code, got.Error.Code)
	})
}

func TestArrivalOrdersCancelAgainstPrompts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag := &agent{}
		_, w := serveAgent(t, ag)

		type seen struct {
			what    string
			arrival uint64
		}
		arrivals := make(chan seen, 3)
		ag.prompt = func(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
			n, _ := acp.Arrival(ctx)
			arrivals <- seen{p.Prompt[0].Text.Text, n}
			<-ctx.Done()
			return acp.PromptResponse{}, ctx.Err()
		}
		ag.cancel = func(ctx context.Context, _ acp.CancelNotification) error {
			n, _ := acp.Arrival(ctx)
			arrivals <- seen{"cancel", n}
			return nil
		}

		// The two prompts run concurrently with each other and with the
		// cancel, so only Arrival tells the agent which prompt the cancel is for.
		w.Send(
			`{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"s","prompt":[{"type":"text","text":"first"}]}}`,
			`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s"}}`,
			`{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":"s","prompt":[{"type":"text","text":"second"}]}}`,
		)

		got := map[string]uint64{}
		for range 3 {
			s := <-arrivals
			got[s.what] = s.arrival
		}
		require.Equal(t, map[string]uint64{"first": 2, "cancel": 3, "second": 4}, got)
	})
}

func TestErrorResponses(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		wantID   string
		wantCode int
	}{
		{
			name:     "not JSON",
			line:     `{"jsonrpc":"2.0","id":1,`,
			wantID:   `null`,
			wantCode: acp.NewParseError(nil).Code,
		},
		{
			name:     "JSON that is not a message",
			line:     `[]`,
			wantID:   `null`,
			wantCode: acp.NewInvalidRequest(nil).Code,
		},
		{
			name:     "duplicate member in params",
			line:     `{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"s","prompt":[],"prompt":[]}}`,
			wantID:   `null`,
			wantCode: acp.NewParseError(nil).Code,
		},
		{
			name:     "invalid UTF-8",
			line:     "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"session/prompt\",\"params\":{\"sessionId\":\"\xff\",\"prompt\":[]}}",
			wantID:   `null`,
			wantCode: acp.NewParseError(nil).Code,
		},
		{
			name:     "required field in another case",
			line:     `{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"s","Prompt":[]}}`,
			wantID:   `1`,
			wantCode: acp.NewInvalidParams(nil).Code,
		},
		{
			name:     "unknown method",
			line:     `{"jsonrpc":"2.0","id":7,"method":"session/unknown","params":{}}`,
			wantID:   `7`,
			wantCode: acp.NewMethodNotFound("").Code,
		},
		{
			name:     "params missing a required field",
			line:     `{"jsonrpc":"2.0","id":"a","method":"session/prompt","params":{"sessionId":"s"}}`,
			wantID:   `"a"`,
			wantCode: acp.NewInvalidParams(nil).Code,
		},
		{
			name:     "params missing a required ID",
			line:     `{"jsonrpc":"2.0","id":4,"method":"session/prompt","params":{"prompt":[]}}`,
			wantID:   `4`,
			wantCode: acp.NewInvalidParams(nil).Code,
		},
		{
			name:     "nested block missing a required union",
			line:     `{"jsonrpc":"2.0","id":5,"method":"session/prompt","params":{"sessionId":"s","prompt":[{"type":"resource"}]}}`,
			wantID:   `5`,
			wantCode: acp.NewInvalidParams(nil).Code,
		},
		{
			name:     "missing string",
			line:     `{"jsonrpc":"2.0","id":10,"method":"session/new","params":{"mcpServers":[]}}`,
			wantID:   `10`,
			wantCode: acp.NewInvalidParams(nil).Code,
		},
		{
			name:     "missing string in a block",
			line:     `{"jsonrpc":"2.0","id":11,"method":"session/prompt","params":{"sessionId":"s","prompt":[{"type":"text"}]}}`,
			wantID:   `11`,
			wantCode: acp.NewInvalidParams(nil).Code,
		},
		{
			name:     "null in a list of strings",
			line:     `{"jsonrpc":"2.0","id":12,"method":"session/new","params":{"cwd":"/a","mcpServers":[{"name":"n","command":"c","args":["-v",null],"env":[]}]}}`,
			wantID:   `12`,
			wantCode: acp.NewInvalidParams(nil).Code,
		},
		{
			name:     "integer out of range",
			line:     `{"jsonrpc":"2.0","id":13,"method":"initialize","params":{"protocolVersion":70000}}`,
			wantID:   `13`,
			wantCode: acp.NewInvalidParams(nil).Code,
		},
		{
			name:     "params member of the wrong type",
			line:     `{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":"s","prompt":"not a list"}}`,
			wantID:   `2`,
			wantCode: acp.NewInvalidParams(nil).Code,
		},
		{
			name:     "params that are not an object",
			line:     `{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":["not","an","object"]}`,
			wantID:   `3`,
			wantCode: acp.NewInvalidParams(nil).Code,
		},
		{
			name:     "handler returns a plain error",
			line:     `{"jsonrpc":"2.0","id":8,"method":"initialize","params":{"protocolVersion":1}}`,
			wantID:   `8`,
			wantCode: acp.NewInternalError(nil).Code,
		},
		{
			name:     "handler returns an error object",
			line:     `{"jsonrpc":"2.0","id":9,"method":"session/prompt","params":{"sessionId":"s","prompt":[]}}`,
			wantID:   `9`,
			wantCode: acp.NewAuthRequired(nil).Code,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ag := &agent{prompt: func(context.Context, acp.PromptRequest) (acp.PromptResponse, error) {
					return acp.PromptResponse{}, acp.NewAuthRequired(nil)
				}}
				_, w := serveAgent(t, ag)
				ag.initialize = func(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
					return acp.InitializeResponse{}, errors.New("boom")
				}
				w.Send(tt.line)
				got := w.Recv()
				require.JSONEq(t, tt.wantID, string(got.ID))
				require.NotNil(t, got.Error)
				require.Equal(t, tt.wantCode, got.Error.Code)
			})
		})
	}
}

func TestProtocolMethodsWaitForInitialize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var handled []string
		w, in, out := acptest.New(t)
		fail := true
		conn := acp.NewAgentSideConnection(&agent{
			initialize: func(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
				if fail {
					fail = false
					return acp.InitializeResponse{}, errors.New("not yet")
				}
				return acp.InitializeResponse{ProtocolVersion: 1}, nil
			},
			prompt: func(_ context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
				handled = append(handled, "prompt "+string(p.SessionId))
				return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
			},
			cancel: func(_ context.Context, p acp.CancelNotification) error {
				handled = append(handled, "cancel "+string(p.SessionId))
				return nil
			},
		}, out, in, nil)
		require.NoError(t, conn.RegisterExtensionRequest("_example.org/status", func(context.Context, string, jsontext.Value) (any, *acp.RequestError) {
			return "ok", nil
		}))
		var served sync.WaitGroup
		served.Go(func() { _ = conn.Serve(context.Background()) })

		prompt := func(id string) string {
			return `{"jsonrpc":"2.0","id":` + id + `,"method":"session/prompt","params":{"sessionId":"s` + id + `","prompt":[]}}`
		}
		initialize := func(id string) string {
			return `{"jsonrpc":"2.0","id":` + id + `,"method":"initialize","params":{"protocolVersion":1}}`
		}
		// Sent in one write, so the first prompt cannot profit from the
		// initialize that follows it.
		go w.Send(
			`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"early"}}`,
			`{"jsonrpc":"2.0","id":1,"method":"_example.org/status"}`,
			prompt("2"), initialize("3"), prompt("4"), initialize("5"), prompt("6"),
		)
		got, _ := w.Await("1", "2", "3", "4", "5", "6")
		require.Nil(t, got["1"].Error)
		require.Equal(t, acp.NewInvalidRequest(nil).Code, got["2"].Error.Code)
		require.NotNil(t, got["3"].Error)
		require.Equal(t, acp.NewInvalidRequest(nil).Code, got["4"].Error.Code)
		require.Nil(t, got["5"].Error)
		require.Nil(t, got["6"].Error)
		w.Close()
		served.Wait()
		require.Equal(t, []string{"prompt s6"}, handled)
	})
}

func TestErrorDataThatIsNotJSONStillAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, w := serveAgent(t, &agent{prompt: func(context.Context, acp.PromptRequest) (acp.PromptResponse, error) {
			return acp.PromptResponse{}, &acp.RequestError{Code: 1, Message: "m", Data: jsontext.Value(`{`)}
		}})
		w.Send(`{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"s","prompt":[]}}`)
		require.Equal(t, acp.NewInternalError(nil).Code, w.Recv().Error.Code)
	})
}

func TestUnknownNotificationIsIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, w := serveAgent(t, &agent{})

		w.Send(
			`{"jsonrpc":"2.0","method":"_example.com/file_opened","params":{"path":"/a"}}`,
			`{"jsonrpc":"2.0","id":1,"method":"_example.com/buffers"}`,
		)

		// The first thing written answers the request: the notification got
		// no reply, and the unknown request got "Method not found".
		got := w.Recv()
		require.JSONEq(t, `1`, string(got.ID))
		require.NotNil(t, got.Error)
		require.Equal(t, acp.NewMethodNotFound("").Code, got.Error.Code)
	})
}

func TestNotificationHandlerCannotWaitForPeer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag, cl := &agent{}, &client{}
		agentConn, clientConn := connect(t, ag, cl)

		got := make(chan error, 1)
		cl.sessionUpdate = func(ctx context.Context, n acp.SessionNotification) error {
			_, err := clientConn.SetSessionMode(ctx, acp.SetSessionModeRequest{SessionId: n.SessionId, ModeId: "ask"})
			got <- err
			return nil
		}
		ag.prompt = func(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
			err := agentConn.SessionUpdate(ctx, agentMessage(p.SessionId, "hello"))
			return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, err
		}

		_, err := clientConn.Prompt(t.Context(), acp.PromptRequest{SessionId: "s", Prompt: []acp.ContentBlock{}})
		require.NoError(t, err)
		require.ErrorIs(t, <-got, acp.ErrWaitInOrder)
	})
}

func TestClosedConnectionFailsCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag := &agent{}
		agentConn, w := serveAgent(t, ag)

		got := make(chan error, 1)
		ag.prompt = func(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
			_, err := agentConn.ReadTextFile(ctx, acp.ReadTextFileRequest{SessionId: p.SessionId, Path: "/a"})
			got <- err
			return acp.PromptResponse{}, err
		}

		w.Send(`{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"s","prompt":[]}}`)
		require.Equal(t, "fs/read_text_file", w.Recv().Method)

		// The client goes away without answering.
		w.Close()
		require.ErrorIs(t, <-got, acp.ErrClosed)

		<-agentConn.Done()
		_, err := agentConn.ReadTextFile(t.Context(), acp.ReadTextFileRequest{SessionId: "s", Path: "/a"})
		require.ErrorIs(t, err, acp.ErrClosed)
	})
}

func TestServeStopsWhenContextIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		ag := &agent{prompt: func(ctx context.Context, _ acp.PromptRequest) (acp.PromptResponse, error) {
			close(started)
			<-ctx.Done()
			return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
		}}
		// The reading goroutine ends only when its reader does, which the
		// wire sees to when the test ends.
		w, in, out := acptest.New(t)
		agentConn := acp.NewAgentSideConnection(ag, out, in, nil)

		ctx, cancel := context.WithCancel(t.Context())
		served := make(chan error, 1)
		go func() { served <- agentConn.Serve(ctx) }()
		w.Send(initLine)
		w.Recv()

		w.Send(`{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"s","prompt":[]}}`)
		<-started
		// The client keeps its end open: only the context stops the agent.
		cancel()

		// The running handler was cancelled and its answer was written
		// before Serve returned.
		got := w.Recv()
		require.JSONEq(t, `{"stopReason":"cancelled"}`, string(got.Result))
		require.ErrorIs(t, <-served, context.Canceled)
	})
}

// agent is an Agent whose behavior a test sets one method at a time. A method
// the test did not set is a nil call, which fails the test, except that
// Initialize succeeds.
type agent struct {
	acp.Agent
	initialize func(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error)
	prompt     func(context.Context, acp.PromptRequest) (acp.PromptResponse, error)
	cancel     func(context.Context, acp.CancelNotification) error
}

func (a *agent) Initialize(ctx context.Context, p acp.InitializeRequest) (acp.InitializeResponse, error) {
	if a.initialize == nil {
		return acp.InitializeResponse{ProtocolVersion: p.ProtocolVersion}, nil
	}
	return a.initialize(ctx, p)
}

func (a *agent) Prompt(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
	return a.prompt(ctx, p)
}

func (a *agent) Cancel(ctx context.Context, p acp.CancelNotification) error {
	return a.cancel(ctx, p)
}

// client is the Client counterpart of agent.
type client struct {
	acp.Client
	sessionUpdate func(context.Context, acp.SessionNotification) error
	readTextFile  func(context.Context, acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error)
	writeTextFile func(context.Context, acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error)
}

func (c *client) WriteTextFile(ctx context.Context, p acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error) {
	return c.writeTextFile(ctx, p)
}

func (c *client) SessionUpdate(ctx context.Context, p acp.SessionNotification) error {
	return c.sessionUpdate(ctx, p)
}

func (c *client) ReadTextFile(ctx context.Context, p acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
	return c.readTextFile(ctx, p)
}

func textBlock(text string) acp.ContentBlock {
	return acp.ContentBlock{Text: &acp.ContentBlockText{Type: "text", Text: text}}
}

func agentMessage(session acp.SessionId, text string) acp.SessionNotification {
	return acp.SessionNotification{
		SessionId: session,
		Update:    acp.SessionUpdate{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{Content: textBlock(text)}},
	}
}

// connect joins an agent and a client with in-memory pipes and serves both
// ends until the test finishes.
func connect(t *testing.T, a acp.Agent, c acp.Client) (*acp.AgentSideConnection, *acp.ClientSideConnection) {
	t.Helper()
	toAgentR, toAgentW := io.Pipe()
	toClientR, toClientW := io.Pipe()
	agentConn := acp.NewAgentSideConnection(a, toClientW, toAgentR, nil)
	clientConn := acp.NewClientSideConnection(c, toAgentW, toClientR, nil)

	var served sync.WaitGroup
	served.Go(func() { _ = agentConn.Serve(context.Background()) })
	served.Go(func() { _ = clientConn.Serve(context.Background()) })
	t.Cleanup(func() {
		for _, end := range []io.Closer{toAgentR, toAgentW, toClientR, toClientW} {
			_ = end.Close()
		}
		served.Wait()
	})
	_, err := clientConn.Initialize(t.Context(), acp.InitializeRequest{ProtocolVersion: acp.ProtocolVersionNumber})
	require.NoError(t, err)
	return agentConn, clientConn
}

// initLine is the request a client opens a connection with.
const initLine = `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":1}}`

// serveAgent serves an agent whose client is the returned raw wire, which has
// sent initialize.
func serveAgent(t *testing.T, a acp.Agent) (*acp.AgentSideConnection, *acptest.Wire) {
	t.Helper()
	w, in, out := acptest.New(t)
	agentConn := acp.NewAgentSideConnection(a, out, in, nil)

	var served sync.WaitGroup
	served.Go(func() { _ = agentConn.Serve(context.Background()) })
	t.Cleanup(func() {
		w.Close()
		served.Wait()
	})
	w.Send(initLine)
	require.Nil(t, w.Recv().Error)
	return agentConn, w
}
