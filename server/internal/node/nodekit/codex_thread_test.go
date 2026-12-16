package nodekit

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func TestCodexThreadTitle(t *testing.T) {
	const raw = "native-thread"
	observed, name := raw, ""
	var reject string
	var reads int
	var writes []string
	title := NewCodexThreadTitle(raw, func(ctx context.Context, method string, params, out any) error {
		p := params.(map[string]any)
		if _, ok := ctx.Deadline(); !ok || p["threadId"] != raw {
			t.Fatalf("unbounded call or wrong ID: %v", p)
		}
		if reject == method {
			return errors.New("unsupported")
		}
		switch method {
		case "thread/read":
			reads++
			if p["includeTurns"] != false {
				t.Fatal("requested the transcript")
			}
			b, _ := json.Marshal(map[string]any{"thread": map[string]string{"id": observed, "name": name}})
			return json.Unmarshal(b, out)
		case "thread/name/set":
			name = p["name"].(string)
			writes = append(writes, name)
			return nil
		default:
			t.Fatalf("unexpected method %q", method)
			return nil
		}
	})
	set := func(s string) {
		t.Helper()
		if err := title.Set(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}
	observed = "different"
	set("Wrong thread")
	observed, name = raw, "Already named"
	set("Unexpected")
	name = ""
	for _, method := range []string{"thread/read", "thread/name/set"} {
		reject = method
		if title.Set(t.Context(), "Unconfirmed") == nil {
			t.Fatalf("%s failure lost", method)
		}
	}
	reject = ""
	set(" First name ")
	set("First name")
	set("Refined")
	name = "My name"
	set("Late result")
	if !slices.Equal(writes, []string{"First name", "Refined"}) || name != "My name" || reads != 7 {
		t.Fatalf("writes = %q, name = %q, reads = %d", writes, name, reads)
	}
}

func TestCodexThreadTitleWithoutCreatingConnection(t *testing.T) {
	var title *CodexThreadTitle
	if err := title.Set(t.Context(), "Late update"); err != nil {
		t.Fatal(err)
	}
}
