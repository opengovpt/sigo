package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/septagon-oss/sigo/sigod/internal/web"
)

// stdio serves, on stdin and stdout, the MCP tools of a running sigod, for AI clients that start their tools
// as programs. It takes the reader's token from SIGOD_TOKEN, and needs no SIGO account.
func stdio(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	url := fs.String("url", "http://127.0.0.1:8080/mcp", "the running sigod's MCP address")
	fs.Parse(args)
	token := os.Getenv("SIGOD_TOKEN")
	os.Unsetenv("SIGOD_TOKEN")
	if token == "" {
		return errors.New("set SIGOD_TOKEN to the reader's token")
	}
	if _, err := web.Secure(*url); err != nil {
		return fmt.Errorf("sigod's address: %w", err)
	}
	if err := relay(ctx, *url, token, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// relay offers, over t, the tools and instructions of the sigod MCP server at url.
func relay(ctx context.Context, url, token string, t mcp.Transport) error {
	client := mcp.NewClient(&mcp.Implementation{Name: "sigod-mcp", Version: version()}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url, HTTPClient: &http.Client{Transport: withBearer{token}}}, nil)
	if err != nil {
		return err
	}
	defer cs.Close()
	server := mcp.NewServer(&mcp.Implementation{Name: "sigod", Version: version()},
		&mcp.ServerOptions{Instructions: cs.InitializeResult().Instructions})
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			return err
		}
		server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return cs.CallTool(ctx, &mcp.CallToolParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
		})
	}
	return server.Run(ctx, t)
}

// withBearer sends the token with each request.
type withBearer struct{ token string }

func (w withBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+w.token)
	return http.DefaultTransport.RoundTrip(r)
}
