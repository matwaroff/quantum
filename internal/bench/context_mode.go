package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

func (tools adjacentTools) contextModeSearch(ctx context.Context, dir string, queries []string) (string, error) {
	cmd := adjacentCommand(ctx, dir, tools.node, tools.contextMode, "--agent", "opencode")
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	in, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	client := contextModeClient{in: json.NewEncoder(in), out: json.NewDecoder(out)}
	text, searchErr := client.search(queries)
	// The MCP server is long-lived. Its tool replies determine success.
	cmd.Process.Kill()
	cmd.Wait()
	if searchErr != nil && diagnostics.Len() != 0 {
		return "", fmt.Errorf("%w: %s", searchErr, strings.TrimSpace(diagnostics.String()))
	}
	return text, searchErr
}

type contextModeClient struct {
	in  *json.Encoder
	out *json.Decoder
	id  int
}

func (client *contextModeClient) search(queries []string) (string, error) {
	if _, err := client.call("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "quantum-bench", "version": "1"},
	}); err != nil {
		return "", err
	}
	if err := client.in.Encode(map[string]string{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		return "", err
	}
	if _, err := client.call("tools/call", map[string]any{
		"name": "ctx_index", "arguments": map[string]string{"path": "handoff"},
	}); err != nil {
		return "", err
	}
	return client.call("tools/call", map[string]any{
		"name": "ctx_search", "arguments": map[string]any{"queries": queries, "scope": "session"},
	})
}

func (client *contextModeClient) call(method string, params map[string]any) (string, error) {
	client.id++
	if err := client.in.Encode(map[string]any{"jsonrpc": "2.0", "id": client.id, "method": method, "params": params}); err != nil {
		return "", err
	}
	for {
		var reply struct {
			ID    int `json:"id"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := client.out.Decode(&reply); err != nil {
			if errors.Is(err, io.EOF) {
				return "", fmt.Errorf("Context Mode closed while awaiting %s", method)
			}
			return "", err
		}
		if reply.ID != client.id {
			continue
		}
		if reply.Error != nil {
			return "", fmt.Errorf("Context Mode %s: %s", method, reply.Error.Message)
		}
		var parts []string
		for _, item := range reply.Result.Content {
			parts = append(parts, item.Text)
		}
		text := strings.Join(parts, "\n")
		if reply.Result.IsError {
			return "", fmt.Errorf("Context Mode %s: %s", method, text)
		}
		return text, nil
	}
}
