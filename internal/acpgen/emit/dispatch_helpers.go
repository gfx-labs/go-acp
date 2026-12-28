// This file is modified from cmd/generate in github.com/coder/acp-go-sdk
// (commit 492745b, Apache-2.0). internal/acpgen/README.md lists the changes.

package emit

import (
	"github.com/gfx-labs/go-acp/internal/acpgen/ir"
)

// invInvalid: return invalid params with compact json-like message
func jInvInvalid() Code {
	return Return(Nil(), ID("NewInvalidParams").Call(Map(String()).Any().Values(Dict{Lit("error"): ID("err").Dot("Error").Call()})))
}

// retToReqErr: wrap error to JSON-RPC request error
func jRetToReqErr() Code { return Return(Nil(), ID("toReqErr").Call(ID("err"))) }

// jUnmarshalValidate emits var p T; json.Unmarshal; p.Validate for the agent.
// It refuses params that lack a member the schema requires.
func jUnmarshalValidate(typeName string) []Code {
	return []Code{
		Var().Id("p").Id(typeName),
		If(List(ID("err")).Op(":=").Qual(jsonPkg, "Unmarshal").Call(ID("params"), Op("&").Id("p"), ID("requireMembers")), ID("err").Op("!=").Nil()).
			Block(jInvInvalid()),
		If(List(ID("err")).Op(":=").Id("p").Dot("Validate").Call(), ID("err").Op("!=").Nil()).
			Block(jInvInvalid()),
	}
}

// jUnmarshalCheck emits var p T; json.Unmarshal; p.Validate for the client.
// The client talks to agents it does not control, so a missing member reads
// as its zero value, and params that fail Validate are logged at debug and
// still handled.
func jUnmarshalCheck(typeName string) []Code {
	return []Code{
		Var().Id("p").Id(typeName),
		If(List(ID("err")).Op(":=").Qual(jsonPkg, "Unmarshal").Call(ID("params"), Op("&").Id("p")), ID("err").Op("!=").Nil()).
			Block(jInvInvalid()),
		If(List(ID("err")).Op(":=").Id("p").Dot("Validate").Call(), ID("err").Op("!=").Nil()).
			Block(ID("c").Dot("conn").Dot("logger").Dot("Debug").Call(Lit("acp: invalid params"), Lit("method"), ID("method"), Lit("err"), ID("err"))),
	}
}

// jAgentAssert returns prelude for interface assertions and the receiver name.
func jAgentAssert(binding ir.MethodBinding, methodName string) ([]Code, string) {
	switch binding {
	case ir.BindAgentLoader:
		return jAssert(ID("a").Dot("agent"), "loader", "AgentLoader")
	case ir.BindAgentExperimental:
		return jAssert(ID("a").Dot("agent"), "exp", optionalInterfaceName("agent", methodName))
	default:
		return nil, "a.agent"
	}
}

// jClientAssert returns prelude for interface assertions and the receiver name.
func jClientAssert(binding ir.MethodBinding, methodName string) ([]Code, string) {
	switch binding {
	case ir.BindClientExperimental:
		return jAssert(ID("c").Dot("client"), "exp", optionalInterfaceName("client", methodName))
	case ir.BindClientTerminal:
		return jAssert(ID("c").Dot("client"), "t", "ClientTerminal")
	default:
		return nil, "c.client"
	}
}

// optionalInterfaceName is the interface that holds one optional method of
// side ("agent" or "client"), such as AgentUnstableForkSession.
func optionalInterfaceName(side, methodName string) string {
	if side == "agent" {
		return "Agent" + methodName
	}
	return "Client" + methodName
}

// jAssert asserts that receiver implements iface, and answers method not
// found when it does not.
func jAssert(receiver Code, assertedName, iface string) ([]Code, string) {
	return []Code{
		List(ID(assertedName), ID("ok")).Op(":=").Add(receiver).Assert(ID(iface)),
		If(Op("!").Id("ok")).Block(Return(Nil(), ID("NewMethodNotFound").Call(ID("method")))),
	}, assertedName
}

// Request call emitters for handlers
func jCallRequestNoResp(recv, methodName string) []Code {
	return []Code{
		If(List(ID("err")).Op(":=").Id(recv).Dot(methodName).Call(ID("ctx"), ID("p")), ID("err").Op("!=").Nil()).Block(jRetToReqErr()),
		Return(Nil(), Nil()),
	}
}

func jCallRequestWithResp(recv, methodName string) []Code {
	return []Code{
		List(ID("resp"), ID("err")).Op(":=").Id(recv).Dot(methodName).Call(ID("ctx"), ID("p")),
		If(ID("err").Op("!=").Nil()).Block(jRetToReqErr()),
		Return(ID("resp"), Nil()),
	}
}

func jCallNotification(recv, methodName string) []Code {
	return []Code{
		If(List(ID("err")).Op(":=").Id(recv).Dot(methodName).Call(ID("ctx"), ID("p")), ID("err").Op("!=").Nil()).Block(jRetToReqErr()),
		Return(Nil(), Nil()),
	}
}
