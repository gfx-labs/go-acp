package acp_test

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/gfx-labs/go-acp/acptest"
	acp "github.com/gfx-labs/go-acp/v2"
)

// The tests run in synctest bubbles so that a message that never arrives
// fails the test as a deadlock at once, instead of hanging until the timeout.
//
// connection.go is the same file as v1's, whose tests cover it further. These
// cover what v2 generates.

func TestPromptIsAcceptedBeforeTheWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag, cl := &agent{}, &client{}
		agentConn, clientConn := connect(t, ag, cl)

		updates := make(chan acp.UpdateSessionNotification)
		cl.sessionUpdate = func(_ context.Context, n acp.UpdateSessionNotification) error {
			updates <- n
			return nil
		}
		cancelled := make(chan acp.SessionId, 1)
		ag.cancel = func(_ context.Context, p acp.CancelSessionNotification) error {
			cancelled <- p.SessionId
			return nil
		}
		ag.prompt = func(_ context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
			return acp.PromptResponse{MessageId: "m-" + acp.MessageId(p.Prompt[0].Text.Text)}, nil
		}

		resp, err := clientConn.Prompt(t.Context(), acp.PromptRequest{SessionId: "s", Prompt: []acp.ContentBlock{textBlock("hi")}})
		require.NoError(t, err)
		require.Equal(t, acp.MessageId("m-hi"), resp.MessageId)

		// The answer ended the request and not the work: updates still come,
		// and the work can be cancelled.
		require.NoError(t, agentConn.SessionUpdate(t.Context(), agentMessage("s", "working")))
		require.Equal(t, "working", (<-updates).Update.AgentMessageChunk.Content.Text.Text)
		require.NoError(t, clientConn.Cancel(t.Context(), acp.CancelSessionNotification{SessionId: "s"}))
		require.Equal(t, acp.SessionId("s"), <-cancelled)
	})
}

func TestClientHandlesParamsThatFailValidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cl := &client{}
		agentConn, _ := connect(t, &agent{}, cl)
		updates := make(chan acp.UpdateSessionNotification, 1)
		cl.sessionUpdate = func(_ context.Context, n acp.UpdateSessionNotification) error {
			updates <- n
			return nil
		}
		require.NoError(t, agentConn.SessionUpdate(t.Context(), agentMessage("", "hi")))
		n := <-updates
		require.Empty(t, n.SessionId)
		require.Equal(t, "hi", n.Update.AgentMessageChunk.Content.Text.Text)
	})
}

func TestAgentRefusesBadParams(t *testing.T) {
	for name, message := range map[string]string{
		"missing list":           `"method":"session/prompt","params":{"sessionId":"s"}`,
		"missing ID":             `"method":"session/prompt","params":{"prompt":[]}`,
		"missing string":         `"method":"session/new","params":{"mcpServers":[]}`,
		"missing string, nested": `"method":"session/prompt","params":{"sessionId":"s","prompt":[{"type":"text"}]}`,
		"missing object":         `"method":"initialize","params":{"protocolVersion":2}`,
		"null in a list":         `"method":"session/new","params":{"cwd":"/a","additionalDirectories":["/b",null]}`,
		"integer out of range":   `"method":"initialize","params":{"protocolVersion":70000,"info":{"name":"c","version":"1"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, w := serveAgent(t, &agent{})
				w.Send(`{"jsonrpc":"2.0","id":1,` + message + `}`)
				got := w.Recv()
				require.NotNil(t, got.Error)
				require.Equal(t, acp.NewInvalidParams(nil).Code, got.Error.Code)
			})
		})
	}
}

func TestProtocolMethodsWaitForInitialize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fail := true
		var handled []string
		w := serve(t, &agent{
			initialize: func(_ context.Context, p acp.InitializeRequest) (acp.InitializeResponse, error) {
				if fail {
					fail = false
					return acp.InitializeResponse{}, errors.New("not yet")
				}
				return initialized(p), nil
			},
			prompt: func(_ context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
				handled = append(handled, "prompt "+string(p.SessionId))
				return acp.PromptResponse{MessageId: "m"}, nil
			},
			cancel: func(_ context.Context, p acp.CancelSessionNotification) error {
				handled = append(handled, "cancel "+string(p.SessionId))
				return nil
			},
		}).wire

		const prompt = `"method":"session/prompt","params":{"sessionId":"s","prompt":[]}}`
		go w.Send(
			`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"early"}}`,
			`{"jsonrpc":"2.0","id":1,`+prompt,
			`{"jsonrpc":"2.0","id":2,`+initMembers,
			`{"jsonrpc":"2.0","id":3,`+prompt,
			`{"jsonrpc":"2.0","id":4,`+initMembers,
			`{"jsonrpc":"2.0","id":5,`+prompt,
		)
		got, _ := w.Await("1", "2", "3", "4", "5")
		require.Equal(t, acp.NewInvalidRequest(nil).Code, got["1"].Error.Code)
		require.NotNil(t, got["2"].Error)
		require.Equal(t, acp.NewInvalidRequest(nil).Code, got["3"].Error.Code)
		require.Nil(t, got["4"].Error)
		require.Nil(t, got["5"].Error)
		require.Equal(t, []string{"prompt s"}, handled)
	})
}

// agent is an Agent whose behavior a test sets one method at a time. A method
// the test did not set is a nil call, which fails the test, except that
// Initialize succeeds.
type agent struct {
	acp.Agent
	initialize func(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error)
	prompt     func(context.Context, acp.PromptRequest) (acp.PromptResponse, error)
	cancel     func(context.Context, acp.CancelSessionNotification) error
}

func (a *agent) Initialize(ctx context.Context, p acp.InitializeRequest) (acp.InitializeResponse, error) {
	if a.initialize == nil {
		return initialized(p), nil
	}
	return a.initialize(ctx, p)
}

func (a *agent) Prompt(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
	return a.prompt(ctx, p)
}

func (a *agent) Cancel(ctx context.Context, p acp.CancelSessionNotification) error {
	return a.cancel(ctx, p)
}

// client is the Client counterpart of agent.
type client struct {
	acp.Client
	sessionUpdate func(context.Context, acp.UpdateSessionNotification) error
}

func (c *client) SessionUpdate(ctx context.Context, p acp.UpdateSessionNotification) error {
	return c.sessionUpdate(ctx, p)
}

func initialized(p acp.InitializeRequest) acp.InitializeResponse {
	return acp.InitializeResponse{ProtocolVersion: p.ProtocolVersion, Info: acp.Implementation{Name: "agent", Version: "1"}}
}

func textBlock(text string) acp.ContentBlock {
	return acp.ContentBlock{Text: &acp.ContentBlockText{Type: "text", Text: text}}
}

func agentMessage(session acp.SessionId, text string) acp.UpdateSessionNotification {
	return acp.UpdateSessionNotification{
		SessionId: session,
		Update:    acp.SessionUpdate{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{MessageId: "m", Content: textBlock(text)}},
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
	_, err := clientConn.Initialize(t.Context(), acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersionNumber,
		Info:            acp.Implementation{Name: "client", Version: "1"},
	})
	require.NoError(t, err)
	return agentConn, clientConn
}

// initMembers ends the request a client opens a connection with.
const initMembers = `"method":"initialize","params":{"protocolVersion":2,"info":{"name":"client","version":"1"}}}`

type served struct {
	conn *acp.AgentSideConnection
	wire *acptest.Wire
}

// serve serves an agent whose client is the returned raw wire.
func serve(t *testing.T, a acp.Agent) served {
	t.Helper()
	w, in, out := acptest.New(t)
	conn := acp.NewAgentSideConnection(a, out, in, nil)
	var running sync.WaitGroup
	running.Go(func() { _ = conn.Serve(context.Background()) })
	t.Cleanup(func() {
		w.Close()
		running.Wait()
	})
	return served{conn, w}
}

// serveAgent is serve with a client that has sent initialize.
func serveAgent(t *testing.T, a acp.Agent) (*acp.AgentSideConnection, *acptest.Wire) {
	t.Helper()
	s := serve(t, a)
	s.wire.Send(`{"jsonrpc":"2.0","id":"init",` + initMembers)
	require.Nil(t, s.wire.Recv().Error)
	return s.conn, s.wire
}
