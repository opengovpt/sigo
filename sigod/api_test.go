package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/opengovpt/sigo/sigod/internal/fake"
	"github.com/opengovpt/sigo/sigod/internal/web"
)

const reader, approver = "reader-token-for-tests-0123456789", "approver-token-for-tests-0123456789"

func testAPI(t *testing.T) (*fake.SIGO, string, *bytes.Buffer) {
	t.Helper()
	f, err := fake.New("u", "p")
	if err != nil {
		t.Fatal(err)
	}
	f.Rows["Módulos"] = [][]string{{"UFCD01", "Deveres", "345", "Quantitativa", "7:00", "true"}}
	f.Rows["Formandos e Inscrições"] = [][]string{{"1000001", "123456789", "Ana Exemplo Teste", "00000000", "1990/03/14"}}
	sigoSrv := httptest.NewServer(f)
	t.Cleanup(sigoSrv.Close)
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c, err := web.New(sigoSrv.URL, "u", "p", logger)
	if err != nil {
		t.Fatal(err)
	}
	_, h := newService(c, reader, approver, logger)
	api := httptest.NewServer(h)
	t.Cleanup(api.Close)
	return f, api.URL, &log
}

func call(t *testing.T, method, url, token string, body any) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestReadsTakeTheReadersToken(t *testing.T) {
	_, api, _ := testAPI(t)
	for _, tok := range []string{"", "wrong-token"} {
		if code, _ := call(t, "GET", api+"/v1/modules", tok, nil); code != http.StatusUnauthorized {
			t.Errorf("token %q: %d, want 401", tok, code)
		}
	}
	code, b := call(t, "GET", api+"/v1/modules", reader, nil)
	var out struct{ Modules []Module }
	json.Unmarshal(b, &out)
	if code != 200 || len(out.Modules) != 1 || out.Modules[0] != (Module{"UFCD01", "Deveres", "345", "QT", 420, true}) {
		t.Fatalf("%d %s", code, b)
	}
	if code, _ := call(t, "GET", api+"/v1/lists/concelhos", reader, nil); code != 200 {
		t.Errorf("a list: %d", code)
	}
	if code, _ := call(t, "GET", api+"/v1/lists/districts", reader, nil); code != http.StatusUnprocessableEntity {
		t.Errorf("a list that is not one: %d", code)
	}
}

func TestATraineeIsFoundByOneOfTheirNumbersAndNotLogged(t *testing.T) {
	_, api, log := testAPI(t)
	if code, _ := call(t, "GET", api+"/v1/trainees", reader, nil); code != http.StatusBadRequest {
		t.Errorf("no filter: %d, want 400", code)
	}
	code, b := call(t, "GET", api+"/v1/trainees?nif=123456789", reader, nil)
	var out struct{ Trainees []Trainee }
	json.Unmarshal(b, &out)
	if code != 200 || len(out.Trainees) != 1 || out.Trainees[0].BirthDate != "1990-03-14" {
		t.Fatalf("%d %s", code, b)
	}
	for _, secret := range []string{"123456789", "Ana", "Exemplo", reader, "jsessionid"} {
		if strings.Contains(log.String(), secret) {
			t.Errorf("the log holds %q", secret)
		}
	}
}

func mcpSession(t *testing.T, api string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: api + "/mcp",
		HTTPClient: &http.Client{Transport: toSigod{at(api+"/mcp", reader)}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func TestAnImportReachesSIGOOnlyWhenAPersonConfirms(t *testing.T) {
	f, api, _ := testAPI(t)
	ctx := context.Background()
	rows := map[string]any{"rows": []map[string]any{{"code": "M01", "area": "345", "name": "Deveres", "active": true, "assessment": "QT", "minutes": 90}}}
	code, b := call(t, "POST", api+"/v1/imports/modules", reader, rows)
	var p Preview
	json.Unmarshal(b, &p)
	if code != http.StatusCreated || p.Status != "pending" || p.Rows != 1 {
		t.Fatalf("prepare: %d %s", code, b)
	}
	code, file := call(t, "GET", api+p.File, reader, nil)
	sum := sha256.Sum256(file)
	if code != 200 || hex.EncodeToString(sum[:]) != p.SHA256 {
		t.Fatalf("the file: %d", code)
	}
	if code, _ := call(t, "POST", api+p.Confirm, reader, nil); code != http.StatusForbidden {
		t.Errorf("confirmed with the reader's token: %d", code)
	}

	cs := mcpSession(t, api)
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
	}
	slices.Sort(names)
	want := []string{"sigo_find_enrolments", "sigo_find_trainees", "sigo_get_import", "sigo_get_list", "sigo_list_actions", "sigo_list_courses", "sigo_list_modules",
		"sigo_prepare_actions_import", "sigo_prepare_courses_import", "sigo_prepare_modules_import", "sigo_prepare_trainees_import"}
	if !slices.Equal(names, want) {
		t.Fatalf("MCP tools %q, want %q", names, want)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "sigo_prepare_modules_import", Arguments: rows})
	if err != nil || res.IsError {
		t.Fatalf("an AI's prepare: %v %+v", err, res)
	}
	var viaAI Preview
	json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &viaAI)
	if viaAI.Status != "pending" || viaAI.ID == p.ID {
		t.Fatalf("an AI's preview: %+v", viaAI)
	}
	if n := len(f.Imports()); n != 0 {
		t.Fatalf("SIGO received %d imports before anyone confirmed", n)
	}

	code, b = call(t, "POST", api+p.Confirm, approver, nil)
	var done Preview
	json.Unmarshal(b, &done)
	im := f.Imports()
	if code != 200 || done.Status != "sent" || done.SIGO == nil || done.SIGO.Message == "" || len(im) != 1 || !bytes.Equal(im[0].Data, file) || im[0].Screen != "Módulos" {
		t.Fatalf("confirm: %d %s, imports %d", code, b, len(im))
	}
	if code, _ := call(t, "POST", api+p.Confirm, approver, nil); code != http.StatusConflict {
		t.Errorf("a second confirmation: %d, want 409", code)
	}
	if code, _ := call(t, "GET", api+p.File, reader, nil); code != http.StatusNotFound {
		t.Errorf("the file after sending: %d, want 404", code)
	}
	if n := len(f.Imports()); n != 1 {
		t.Fatalf("SIGO received %d imports, want 1", n)
	}
}

func TestImportProblemsNameTheirRowsNotTheirValues(t *testing.T) {
	f, api, _ := testAPI(t)
	row := map[string]any{"name": "Ana Exemplo Teste", "birthDate": "1990-03-14", "sex": "F", "document": "C",
		"documentNumber": "00000000 0 ZZ4", "nif": "123456780", "nationality": "PT", "origin": "PT", "birthplace": "9999"}
	code, b := call(t, "POST", api+"/v1/imports/trainees", reader, map[string]any{"rows": []any{row}})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("%d %s", code, b)
	}
	for _, loc := range []string{"body.rows[0].nif", "body.rows[0].birthplace"} {
		if !strings.Contains(string(b), loc) {
			t.Errorf("no problem at %s: %s", loc, b)
		}
	}
	for _, v := range []string{"123456780", "9999"} {
		if strings.Contains(string(b), v) {
			t.Errorf("the answer repeats the value %s: %s", v, b)
		}
	}
	if len(f.Imports()) != 0 {
		t.Fatal("SIGO received an import")
	}
}

func TestMCPTakesOnlyTheReadersToken(t *testing.T) {
	_, api, _ := testAPI(t)
	for tok, want := range map[string]int{"": 401, "wrong-token": 401, approver: 403} {
		if code, _ := call(t, "POST", api+"/mcp", tok, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); code != want {
			t.Errorf("MCP with %q: %d, want %d", tok, code, want)
		}
	}
}

func TestTheOpenAPIDocumentIsPublicAndComplete(t *testing.T) {
	_, api, _ := testAPI(t)
	code, b := call(t, "GET", api+"/openapi.json", "", nil)
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		}
	}
	json.Unmarshal(b, &doc)
	if code != 200 || len(doc.Paths) != 13 || doc.Paths["/v1/imports/{id}/confirm"]["post"].OperationID != "confirm-import" {
		t.Fatalf("%d, %d paths", code, len(doc.Paths))
	}
}

// huma's own checks, the library's and the read filters' never repeat a value, over HTTP or MCP.
func TestErrorsNeverRepeatWhatWasSent(t *testing.T) {
	_, api, _ := testAPI(t)
	row := map[string]any{"name": "Ana Exemplo Teste", "birthDate": "1990-03-14", "sex": "F", "document": "C",
		"documentNumber": "00000000 0 ZZ4", "nif": "12345678X", "postalCode": "4700123", "nationality": "PT", "origin": "PT"}
	rows := map[string]any{"rows": []any{row}}
	code, b := call(t, "POST", api+"/v1/imports/trainees", reader, rows)
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(b), "body.rows[0].nif") {
		t.Fatalf("%d %s", code, b)
	}
	for _, q := range []string{"nif=12345678X", "name=Ana&birthDate=14/03/1990"} {
		c, body := call(t, "GET", api+"/v1/trainees?"+q, reader, nil)
		if c != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", q, c, body)
		}
		b = append(b, body...)
	}
	cs := mcpSession(t, api)
	for _, tc := range []struct {
		tool string
		args any
	}{{"sigo_prepare_trainees_import", rows}, {"sigo_find_trainees", map[string]any{"nif": "12345678X"}},
		{"sigo_find_trainees", map[string]any{"name": "Ana", "birthDate": "14/03/1990"}}} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
		if err != nil || !res.IsError {
			t.Fatalf("%s: %v %+v", tc.tool, err, res)
		}
		b = append(b, res.Content[0].(*mcp.TextContent).Text...)
	}
	for _, v := range []string{"12345678X", "4700123", "14/03/1990"} {
		if strings.Contains(string(b), v) {
			t.Errorf("an answer repeats %s: %s", v, b)
		}
	}
}

// A filter of spaces is no filter: it would list every trainee or enrolment.
func TestABlankFilterIsNoFilter(t *testing.T) {
	f, api, _ := testAPI(t)
	f.Rows["Gestão de Inscrições"] = [][]string{{"1000001", "Ana Exemplo Teste", "00000000", "10000001", "2027/01/04", "Curso", "Frequência", "Empregado"}}
	for _, q := range []string{"/v1/trainees?name=%20%20%20", "/v1/trainees?document=%20", "/v1/enrolments?document=%20", "/v1/enrolments?name=%20%20%20"} {
		if code, b := call(t, "GET", api+q, reader, nil); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", q, code, b)
		}
	}
	res, err := mcpSession(t, api).CallTool(context.Background(), &mcp.CallToolParams{Name: "sigo_find_trainees", Arguments: map[string]any{"document": " "}})
	if err != nil || !res.IsError {
		t.Fatalf("MCP with a blank document: %v %+v", err, res)
	}
}

// MCP arguments meet the HTTP request's rules: here, a list longer than the API takes.
func TestMCPArgumentsMeetTheSameRules(t *testing.T) {
	_, api, _ := testAPI(t)
	rows := make([]any, 5001)
	for i := range rows {
		rows[i] = map[string]any{"code": "M01", "area": "345", "name": "Deveres", "assessment": "QT", "minutes": 90}
	}
	res, err := mcpSession(t, api).CallTool(context.Background(), &mcp.CallToolParams{Name: "sigo_prepare_modules_import", Arguments: map[string]any{"rows": rows}})
	if err != nil || !res.IsError {
		t.Fatalf("5001 rows over MCP: %v %+v", err, res != nil && !res.IsError)
	}
}

// An AI learns from the server how the tools fit together, and each tool says what it returns and that it
// changes nothing in SIGO; what the tools return matches what they say.
func TestMCPDescribesItselfAndKeepsItsWord(t *testing.T) {
	_, api, _ := testAPI(t)
	cs := mcpSession(t, api)
	ctx := context.Background()
	if in := cs.InitializeResult().Instructions; !strings.Contains(in, "no tool can confirm") {
		t.Errorf("instructions: %q", in)
	}
	schemas := map[string]*jsonschema.Resolved{}
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		a := tool.Annotations
		if a == nil || a.DestructiveHint == nil || *a.DestructiveHint || tool.Description == "" || tool.OutputSchema == nil {
			t.Errorf("%s: annotations %+v, output schema %v", tool.Name, a, tool.OutputSchema != nil)
			continue
		}
		if a.ReadOnlyHint != !strings.HasPrefix(tool.Name, "sigo_prepare_") {
			t.Errorf("%s: read-only %v", tool.Name, a.ReadOnlyHint)
		}
		if world := strings.HasPrefix(tool.Name, "sigo_list_") || strings.HasPrefix(tool.Name, "sigo_find_"); a.OpenWorldHint == nil || *a.OpenWorldHint != world {
			t.Errorf("%s: reaches SIGO %v, says %v", tool.Name, world, a.OpenWorldHint)
		}
		in, _ := json.Marshal(tool.InputSchema)
		if field, ok := map[string]string{"sigo_prepare_modules_import": `"assessment"`, "sigo_prepare_courses_import": `"finalGrade"`,
			"sigo_prepare_actions_import": `"regime"`, "sigo_prepare_trainees_import": `"birthDate"`}[tool.Name]; ok && !strings.Contains(string(in), field) {
			t.Errorf("%s takes another tool's rows: %s", tool.Name, in)
		}
		b, _ := json.Marshal(tool.OutputSchema)
		var s jsonschema.Schema
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		if schemas[tool.Name], err = s.Resolve(nil); err != nil {
			t.Fatalf("%s: %v", tool.Name, err)
		}
	}
	module := map[string]any{"code": "M01", "area": "345", "name": "Deveres", "assessment": "QT", "minutes": 90}
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"sigo_list_modules", nil}, {"sigo_list_courses", nil}, {"sigo_list_actions", nil},
		{"sigo_find_trainees", map[string]any{"nif": "123456789"}}, {"sigo_find_enrolments", map[string]any{"sigo": "1000001"}},
		{"sigo_get_list", map[string]any{"name": "regimes"}}, {"sigo_prepare_modules_import", map[string]any{"rows": []any{module}}},
	}
	for _, c := range calls {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil || res.IsError || res.StructuredContent == nil {
			t.Fatalf("%s: %v %+v", c.tool, err, res)
		}
		var out any
		json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &out)
		if err := schemas[c.tool].Validate(out); err != nil {
			t.Errorf("%s returned what its schema does not allow: %v", c.tool, err)
		}
		if c.tool == "sigo_prepare_modules_import" {
			id := out.(map[string]any)["id"]
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "sigo_get_import", Arguments: map[string]any{"id": id}})
			if err != nil || res.IsError {
				t.Fatalf("sigo_get_import: %v %+v", err, res)
			}
			json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &out)
			if err := schemas["sigo_get_import"].Validate(out); err != nil {
				t.Errorf("sigo_get_import returned what its schema does not allow: %v", err)
			}
		}
	}
}

// sigod mcp offers a running sigod's tools and instructions to AIs that start their tools as programs.
func TestTheStdioRelayOffersTheSameTools(t *testing.T) {
	_, api, _ := testAPI(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	go relay(ctx, at(api+"/mcp", reader), serverSide)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	direct := mcpSession(t, api)
	names := func(cs *mcp.ClientSession) (out []string) {
		for tool, err := range cs.Tools(ctx, nil) {
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, tool.Name)
		}
		slices.Sort(out)
		return out
	}
	if got, want := names(cs), names(direct); len(got) == 0 || !slices.Equal(got, want) {
		t.Fatalf("the relay offers %q, sigod %q", got, want)
	}
	if cs.InitializeResult().Instructions != direct.InitializeResult().Instructions {
		t.Error("the relay lost the instructions")
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "sigo_list_modules"})
	if err != nil || res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "UFCD01") {
		t.Fatalf("a read through the relay: %v %+v", err, res)
	}
}

// Behind a TLS proxy, /mcp is asked for by sigod's public name, on a loopback listener: it must still answer.
func TestMCPAnswersBehindAProxy(t *testing.T) {
	_, api, _ := testAPI(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	req, _ := http.NewRequest("POST", api+"/mcp", strings.NewReader(body))
	req.Host = "sigod.example.org"
	req.Header.Set("Authorization", "Bearer "+reader)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(b), "sigo_list_modules") {
		t.Fatalf("%d %s", res.StatusCode, b)
	}
}

// sigod mcp sends the reader's token only over https, or to this machine.
func TestTheRelaySendsItsTokenOnlySafely(t *testing.T) {
	t.Setenv("SIGOD_TOKEN", reader)
	err := stdio(context.Background(), []string{"-url", "http://sigod.example.org/mcp"})
	if err == nil || !strings.Contains(err.Error(), "neither https") {
		t.Fatalf("got %v", err)
	}
}
