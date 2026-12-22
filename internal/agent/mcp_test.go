package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A tool call must reach the app as the right request and come back.
func TestMCP(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "termide")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	var got Request
	srv := &Server{Handle: func(r Request) (Response, error) {
		got = r
		if r.Kind == "close" {
			return Response{}, errors.New("not yours")
		}
		code := 0
		return Response{Windows: []Window{{ID: "w1", State: "finished", ExitCode: &code, Output: "ok"}}}, nil
	}}
	sock := filepath.Join(dir, "s")
	if err := srv.Listen(sock); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	t.Setenv(EnvSocket, sock)
	t.Setenv(EnvPane, "t1")

	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	if _, err := newMCP().Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "run", Arguments: map[string]any{
		"command": "make", "title": "Build", "place": "float", "wait_seconds": 5,
	}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	if got.Kind != "run" || got.Pane != "t1" || got.Command != "make" || got.Message != "Build" || got.Place != "float" || got.Timeout != 5 {
		t.Errorf("request %+v", got)
	}
	if out, _ := json.Marshal(res.StructuredContent); !strings.Contains(string(out), `"exit_code":0`) {
		t.Errorf("result %s", out)
	}
	res, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "close", Arguments: map[string]any{"window": "w1"}})
	if err != nil || !res.IsError {
		t.Errorf("a refusal must be reported as an error: %v %+v", err, res)
	}
}
