package load

import "testing"

func mustMerge(t *testing.T, stableMeta *Meta, stableSchema *Schema, unstableMeta *Meta, unstableSchema *Schema) (*Meta, *Schema) {
	t.Helper()
	meta, schema, err := MergeStableAndUnstable(stableMeta, stableSchema, unstableMeta, unstableSchema)
	if err != nil {
		t.Fatalf("MergeStableAndUnstable returned error: %v", err)
	}
	if meta == nil {
		t.Fatalf("MergeStableAndUnstable returned nil meta")
	}
	if schema == nil {
		t.Fatalf("MergeStableAndUnstable returned nil schema")
	}
	return meta, schema
}

func ref(defName string) *Definition {
	return &Definition{Ref: "#/$defs/" + defName}
}

func TestMergeStableAndUnstable(t *testing.T) {
	t.Run("unstable-only method adds unstable-prefixed root type", func(t *testing.T) {
		stableMeta := &Meta{Version: 1}
		stableSchema := &Schema{Defs: map[string]*Definition{}}

		unstableMeta := &Meta{Version: 1, AgentMethods: map[string]string{"foo": "unstable/foo"}}
		unstableSchema := &Schema{Defs: map[string]*Definition{
			"FooRequest": {
				Type:    "object",
				XMethod: "unstable/foo",
				XSide:   "agent",
			},
		}}

		combinedMeta, combinedSchema := mustMerge(t, stableMeta, stableSchema, unstableMeta, unstableSchema)

		if combinedMeta.AgentMethods["foo"] != "unstable/foo" {
			t.Fatalf("combined meta missing unstable method: got %q", combinedMeta.AgentMethods["foo"])
		}
		if combinedSchema.Defs["UnstableFooRequest"] == nil {
			t.Fatalf("expected UnstableFooRequest definition to be added")
		}
		if _, ok := combinedSchema.Defs["FooRequest"]; ok {
			t.Fatalf("did not expect FooRequest to be present in merged defs")
		}
		if got := combinedSchema.Defs["UnstableFooRequest"].XMethod; got != "unstable/foo" {
			t.Fatalf("UnstableFooRequest.XMethod mismatch: got %q", got)
		}
		if got := combinedSchema.Defs["UnstableFooRequest"].XSide; got != "agent" {
			t.Fatalf("UnstableFooRequest.XSide mismatch: got %q", got)
		}
	})

	t.Run("allows omitted unstable version", func(t *testing.T) {
		stableMeta := &Meta{Version: 2}
		stableSchema := &Schema{Defs: map[string]*Definition{}}

		unstableMeta := &Meta{AgentMethods: map[string]string{"foo": "unstable/foo"}}
		unstableSchema := &Schema{Defs: map[string]*Definition{
			"FooRequest": {
				Type:    "object",
				XMethod: "unstable/foo",
				XSide:   "agent",
			},
		}}

		combinedMeta, _ := mustMerge(t, stableMeta, stableSchema, unstableMeta, unstableSchema)

		if combinedMeta.Version != stableMeta.Version {
			t.Fatalf("expected merged version %d, got %d", stableMeta.Version, combinedMeta.Version)
		}
		if combinedMeta.AgentMethods["foo"] != "unstable/foo" {
			t.Fatalf("combined meta missing unstable method: got %q", combinedMeta.AgentMethods["foo"])
		}
	})

	t.Run("shared definitions have one type, with the unstable shape", func(t *testing.T) {
		wrapper := func() *Definition {
			return &Definition{Type: "object", Properties: map[string]*Definition{"leaf": ref("Leaf")}}
		}
		stableSchema := &Schema{Defs: map[string]*Definition{
			"Wrapper": wrapper(),
			"Leaf":    {Description: "stable leaf", Type: "object"},
		}}
		unstableMeta := &Meta{Version: 1, AgentMethods: map[string]string{"foo": "unstable/foo"}}
		unstableSchema := &Schema{Defs: map[string]*Definition{
			"FooRequest": {
				Type:    "object",
				XMethod: "unstable/foo",
				XSide:   "agent",
				Properties: map[string]*Definition{
					"wrapper": ref("Wrapper"),
					"extra":   ref("Extra"),
				},
			},
			"Wrapper": wrapper(),
			// Changed, and reached only through the unchanged Wrapper.
			"Leaf": {Description: "unstable leaf", Type: "object", Properties: map[string]*Definition{
				"added": {Type: "object", AdditionalProperties: ref("Added")},
			}},
			"Added": {Type: "string"},
			"Extra": {Type: "string"},
		}}

		_, combined := mustMerge(t, &Meta{Version: 1}, stableSchema, unstableMeta, unstableSchema)

		if got := combined.Defs["Leaf"].Description; got != "unstable leaf" {
			t.Fatalf("Leaf is not the unstable version: %q", got)
		}
		// What only the shared definition brings in keeps its name.
		if combined.Defs["Added"] == nil {
			t.Fatalf("expected Added to be there under its own name")
		}
		for _, name := range []string{"UnstableWrapper", "UnstableLeaf", "UnstableAdded", "Extra"} {
			if combined.Defs[name] != nil {
				t.Fatalf("did not expect %s", name)
			}
		}
		request := combined.Defs["UnstableFooRequest"]
		if got := request.Properties["wrapper"].Ref; got != "#/$defs/Wrapper" {
			t.Fatalf("wrapper refers to %q", got)
		}
		if got := request.Properties["extra"].Ref; got != "#/$defs/UnstableExtra" || combined.Defs["UnstableExtra"] == nil {
			t.Fatalf("extra refers to %q", got)
		}
		if got := unstableSchema.Defs["FooRequest"].Properties["extra"].Ref; got != "#/$defs/Extra" {
			t.Fatalf("the unstable input schema was changed: %q", got)
		}
	})

	t.Run("no duplication for identical referenced types", func(t *testing.T) {
		stableMeta := &Meta{Version: 1}
		stableSchema := &Schema{Defs: map[string]*Definition{
			"Shared": {Description: "shared", Type: "object"},
		}}

		unstableMeta := &Meta{Version: 1, AgentMethods: map[string]string{"foo": "unstable/foo"}}
		unstableSchema := &Schema{Defs: map[string]*Definition{
			"FooRequest": {
				Type:    "object",
				XMethod: "unstable/foo",
				XSide:   "agent",
				Properties: map[string]*Definition{
					"shared": ref("Shared"),
				},
			},
			// Identical to stable; should not be duplicated.
			"Shared": {Description: "shared", Type: "object"},
		}}

		_, combinedSchema := mustMerge(t, stableMeta, stableSchema, unstableMeta, unstableSchema)

		if combinedSchema.Defs["UnstableFooRequest"] == nil {
			t.Fatalf("expected UnstableFooRequest definition to be added")
		}
		if combinedSchema.Defs["UnstableShared"] != nil {
			t.Fatalf("did not expect UnstableShared to be created for identical definition")
		}
		unstableReq := combinedSchema.Defs["UnstableFooRequest"]
		if unstableReq.Properties == nil || unstableReq.Properties["shared"] == nil {
			t.Fatalf("expected UnstableFooRequest to have shared property")
		}
		if got := unstableReq.Properties["shared"].Ref; got != "#/$defs/Shared" {
			t.Fatalf("expected shared ref to remain pointing at stable Shared; got %q", got)
		}
	})

	t.Run("promotes changed shared defs and pulls in new dependencies", func(t *testing.T) {
		stableMeta := &Meta{Version: 1, AgentMethods: map[string]string{"session_new": "session/new"}}
		stableSchema := &Schema{Defs: map[string]*Definition{
			"NewSessionResponse": {
				Type:    "object",
				XMethod: "session/new",
				XSide:   "agent",
				Properties: map[string]*Definition{
					"sessionId": {Type: "string"},
				},
			},
		}}

		unstableMeta := &Meta{Version: 1}
		unstableSchema := &Schema{Defs: map[string]*Definition{
			"NewSessionResponse": {
				Type:    "object",
				XMethod: "session/new",
				XSide:   "agent",
				Properties: map[string]*Definition{
					"sessionId": {Type: "string"},
					"models":    ref("SessionModelState"),
				},
			},
			"SessionModelState": {
				Type: "object",
				Properties: map[string]*Definition{
					"currentModelId": {Type: "string"},
				},
			},
		}}

		_, combinedSchema := mustMerge(t, stableMeta, stableSchema, unstableMeta, unstableSchema)

		merged := combinedSchema.Defs["NewSessionResponse"]
		if merged == nil {
			t.Fatalf("expected NewSessionResponse to exist")
		}
		if merged.Properties == nil || merged.Properties["models"] == nil {
			t.Fatalf("expected promoted NewSessionResponse to contain models")
		}
		if got := merged.Properties["models"].Ref; got != "#/$defs/SessionModelState" {
			t.Fatalf("expected models ref to SessionModelState; got %q", got)
		}
		if combinedSchema.Defs["SessionModelState"] == nil {
			t.Fatalf("expected SessionModelState dependency to be copied from unstable")
		}
	})

	t.Run("stable defs are not mutated", func(t *testing.T) {
		stableMeta := &Meta{Version: 1, AgentMethods: map[string]string{"stable": "stable/method"}}
		unstableMeta := &Meta{Version: 1, AgentMethods: map[string]string{"foo": "unstable/foo"}}

		stableParams := &Definition{Description: "stable params", Type: "object"}
		stableReq := &Definition{
			Type:    "object",
			XMethod: "stable/method",
			XSide:   "agent",
			Properties: map[string]*Definition{
				"params": ref("FooParams"),
			},
		}
		stableSchema := &Schema{Defs: map[string]*Definition{
			"FooParams":     stableParams,
			"StableRequest": stableReq,
		}}

		unstableSchema := &Schema{Defs: map[string]*Definition{
			"FooRequest": {
				Type:    "object",
				XMethod: "unstable/foo",
				XSide:   "agent",
				Properties: map[string]*Definition{
					"params": ref("FooParams"),
				},
			},
			"FooParams": {Description: "unstable params", Type: "object"},
		}}

		_, _ = mustMerge(t, stableMeta, stableSchema, unstableMeta, unstableSchema)

		if got := stableSchema.Defs["FooParams"].Description; got != "stable params" {
			t.Fatalf("expected stable FooParams description to remain unchanged; got %q", got)
		}
		if got := stableSchema.Defs["StableRequest"].Properties["params"].Ref; got != "#/$defs/FooParams" {
			t.Fatalf("expected stable StableRequest refs to remain unchanged; got %q", got)
		}
		if got := stableMeta.AgentMethods["stable"]; got != "stable/method" {
			t.Fatalf("expected stable meta to remain unchanged; got %q", got)
		}
	})
}
