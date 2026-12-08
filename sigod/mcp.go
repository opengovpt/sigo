package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/opengovpt/sigo/sigod/internal/web"
)

// stdio serves, on stdin and stdout, the MCP tools of a running sigod, for AI clients that start their tools
// as programs. It takes the reader's token from SIGOD_TOKEN, and needs no SIGO account. Given neither a token
// nor an address, it finds sigod app running on this computer, by the note sigod app leaves for it.
func stdio(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	address := fs.String("url", "http://127.0.0.1:8080/mcp", "the running sigod's MCP address")
	fs.Parse(args)
	token := os.Getenv("SIGOD_TOKEN")
	os.Unsetenv("SIGOD_TOKEN")
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "url" })
	find := at(*address, token)
	if token == "" && !given {
		find = fromNote
	} else if token == "" {
		return errors.New("set SIGOD_TOKEN to the reader's token")
	}
	if _, err := web.Secure(*address); err != nil {
		return fmt.Errorf("sigod's address: %w", err)
	}
	if err := relay(ctx, find, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// at names a sigod by its MCP address and its reader's token.
func at(address, token string) func() (note, error) {
	return func() (note, error) { return note{URL: address, Token: token}, nil }
}

// fromNote names the sigod app running on this computer.
func fromNote() (note, error) {
	if n, err := readNote(); err == nil {
		// The token goes only to the sigod that wrote the note: a run that was killed leaves it behind.
		if _, ok := running(context.Background(), n); ok {
			return n, nil
		}
	}
	return note{}, errors.New("sigod app is not running on this computer: start it, or set SIGOD_TOKEN to a running sigod's reader's token")
}

// relay offers, over t, the tools and instructions of the sigod MCP server that find names.
func relay(ctx context.Context, find func() (note, error), t mcp.Transport) error {
	first, err := find()
	if err != nil {
		return err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "sigod-mcp", Version: version()}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: first.URL, HTTPClient: &http.Client{Transport: toSigod{find}}}, nil)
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

// toSigod sends each request to the sigod that find names, with its reader's token. It asks before each one:
// sigod app, started again, has a new token, and may have a new port.
type toSigod struct{ find func() (note, error) }

func (t toSigod) RoundTrip(r *http.Request) (*http.Response, error) {
	n, err := t.find()
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(n.URL)
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host, r.Host = u.Scheme, u.Host, u.Host
	r.Header.Set("Authorization", "Bearer "+n.Token)
	return http.DefaultTransport.RoundTrip(r)
}
