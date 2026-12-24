package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDiagnosticsPublishedBeforeHandlerAreDelivered(t *testing.T) {
	c := &Client{}
	h := (*handler)(c)
	const method = "textDocument/publishDiagnostics"
	h.Notify(method, json.RawMessage(`{"uri":"file:///workspace/main.go","diagnostics":[{"message":"obsolete"}]}`))
	h.Notify(method, json.RawMessage(`{"uri":"file:///workspace/main.go","diagnostics":[{"message":"latest"}]}`))
	var got []string
	c.SetDiagnosticsHandler(func(_ string, _ *int, items []Diagnostic) {
		got = append(got, items[0].Message)
	})
	h.Notify(method, json.RawMessage(`{"uri":"file:///workspace/main.go","diagnostics":[{"message":"live"}]}`))
	if strings.Join(got, ",") != "latest,live" {
		t.Fatalf("diagnostics delivered out of order: %v", got)
	}
}

func TestColumns(t *testing.T) {
	// a=1 byte, 中=3 bytes/1 UTF-16 unit, 🎉=4 bytes/2 units, é as e+U+0301
	// (a combining mark, its own code point).
	line := "a中🎉éx\r"
	type pt struct{ bytes, u16, u8, u32 int }
	for _, p := range []pt{
		{0, 0, 0, 0},
		{1, 1, 1, 1},   // after a
		{4, 2, 4, 2},   // after 中
		{8, 4, 8, 3},   // after 🎉
		{9, 5, 9, 4},   // after e
		{11, 6, 11, 5}, // after the combining mark
		{12, 7, 12, 6}, // after x
		{13, 8, 13, 7}, // after \r, kept by a CRLF line read raw
	} {
		if got := ColumnToLSP(line, p.bytes, UTF16); got != p.u16 {
			t.Errorf("ToLSP(%d, utf-16) = %d, want %d", p.bytes, got, p.u16)
		}
		if got := ColumnToLSP(line, p.bytes, UTF8); got != p.u8 {
			t.Errorf("ToLSP(%d, utf-8) = %d, want %d", p.bytes, got, p.u8)
		}
		if got := ColumnToLSP(line, p.bytes, UTF32); got != p.u32 {
			t.Errorf("ToLSP(%d, utf-32) = %d, want %d", p.bytes, got, p.u32)
		}
		if got := ColumnFromLSP(line, p.u16, UTF16); got != p.bytes {
			t.Errorf("FromLSP(%d, utf-16) = %d, want %d", p.u16, got, p.bytes)
		}
		if got := ColumnFromLSP(line, p.u8, UTF8); got != p.bytes {
			t.Errorf("FromLSP(%d, utf-8) = %d, want %d", p.u8, got, p.bytes)
		}
		if got := ColumnFromLSP(line, p.u32, UTF32); got != p.bytes {
			t.Errorf("FromLSP(%d, utf-32) = %d, want %d", p.u32, got, p.bytes)
		}
	}
	// Inside the surrogate pair of 🎉: its start.
	if got := ColumnFromLSP(line, 3, UTF16); got != 4 {
		t.Errorf("mid-surrogate = %d, want 4", got)
	}
	// Inside 中's bytes: counts from its start.
	if got := ColumnToLSP(line, 2, UTF16); got != 1 {
		t.Errorf("mid-rune = %d, want 1", got)
	}
	if got := ColumnFromLSP(line, 6, UTF8); got != 4 {
		t.Errorf("utf-8 mid-rune = %d, want 4", got)
	}
	// Past the end clamps.
	if got := ColumnFromLSP("ab", 99, UTF16); got != 2 {
		t.Errorf("past end = %d", got)
	}
	if got := ColumnToLSP("ab", 99, UTF16); got != 2 {
		t.Errorf("past end = %d", got)
	}
	// Invalid UTF-8 counts a byte per unit and does not panic.
	if got := ColumnToLSP("a\xffb", 3, UTF16); got != 3 {
		t.Errorf("invalid = %d", got)
	}
	if NegotiatedEncoding("") != UTF16 || NegotiatedEncoding("utf-8") != UTF8 || NegotiatedEncoding("ucs-2") != UTF16 {
		t.Error("NegotiatedEncoding")
	}
}

func TestParseLocations(t *testing.T) {
	loc := `{"uri":"file:///a.go","range":{"start":{"line":1,"character":2},"end":{"line":1,"character":5}}}`
	link := `{"targetUri":"file:///b.go","targetRange":{"start":{"line":0,"character":0},"end":{"line":9,"character":1}},"targetSelectionRange":{"start":{"line":3,"character":5},"end":{"line":3,"character":8}}}`
	for _, tc := range []struct {
		raw   string
		want  []Location
		isErr bool
	}{
		{"null", nil, false},
		{"", nil, false},
		{"[]", []Location{}, false},
		{loc, []Location{{URI: "file:///a.go", Range: Range{Position{1, 2}, Position{1, 5}}}}, false},
		{"[" + loc + "," + loc + "]", []Location{{URI: "file:///a.go", Range: Range{Position{1, 2}, Position{1, 5}}}, {URI: "file:///a.go", Range: Range{Position{1, 2}, Position{1, 5}}}}, false},
		{"[" + link + "]", []Location{{URI: "file:///b.go", Range: Range{Position{3, 5}, Position{3, 8}}}}, false},
		{`"nope"`, nil, true},
		{`[{"foo":1}]`, nil, true},
		{`{"uri":`, nil, true},
	} {
		got, err := ParseLocations(json.RawMessage(tc.raw))
		if (err != nil) != tc.isErr {
			t.Errorf("%s: err = %v", tc.raw, err)
			continue
		}
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %v", tc.raw, got)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: [%d] = %v, want %v", tc.raw, i, got[i], tc.want[i])
			}
		}
	}
}

func TestReadMessage(t *testing.T) {
	in := "Content-Length: 2\r\nContent-Type: application/vscode-jsonrpc; charset=utf-8\r\n\r\n{}" +
		"Content-Length: 7\r\n\r\n{\"a\":1}"
	r := bufio.NewReader(strings.NewReader(in))
	for _, want := range []string{"{}", `{"a":1}`} {
		got, err := ReadMessage(r)
		if err != nil || string(got) != want {
			t.Fatalf("got %q, %v", got, err)
		}
	}
	if _, err := ReadMessage(r); err != io.EOF {
		t.Errorf("end: %v", err)
	}
	for _, bad := range []string{"Content-Length: x\r\n\r\n", "garbage\r\n\r\n", "Content-Length: 99\r\n\r\n{}"} {
		if _, err := ReadMessage(bufio.NewReader(strings.NewReader(bad))); err == nil || err == io.EOF {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

// fakeServer is an in-process language server that answers from a
// script, for testing the client without gopls.
type fakeServer struct {
	t   *testing.T
	in  *bufio.Reader
	out io.Writer
	mu  sync.Mutex
	got []string // methods received, in order

	documentSymbols       func(params json.RawMessage) string
	documentHighlights    func(params json.RawMessage) string
	signatureHelp         func(params json.RawMessage) string
	completion            func(params json.RawMessage) string
	completionItemResolve func(params json.RawMessage) string
	definition            func(params json.RawMessage) string // raw result
	inlayHints            func(params json.RawMessage) string
	semanticTokens        func(method string, params json.RawMessage) string
	documentLinks         func(params json.RawMessage) string
	documentLinkResolve   func(params json.RawMessage) string
	selectionRanges       func(params json.RawMessage) string
	navigation            func(method string, params json.RawMessage) string
	watchedFiles          func(params json.RawMessage)
	initializeParams      json.RawMessage
	caps                  string
	configWant            string               // what the test expects for workspace/configuration; "" is [null,null]
	replies               chan json.RawMessage // results of our requests to the client
}

func newFake(t *testing.T) (*fakeServer, io.Reader, io.WriteCloser) {
	cr, sw := io.Pipe() // server → client
	sr, cw := io.Pipe() // client → server
	f := &fakeServer{t: t, in: bufio.NewReader(sr), out: sw, replies: make(chan json.RawMessage, 8),
		caps: `{"positionEncoding":"utf-8","textDocumentSync":{"openClose":true,"change":2},"definitionProvider":true}`}
	t.Cleanup(func() { sw.Close(); sr.Close() })
	return f, cr, cw
}

func (f *fakeServer) send(v string) {
	if err := WriteMessage(f.out, []byte(v)); err != nil {
		f.t.Log("fake send:", err)
	}
}

func (f *fakeServer) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

func (f *fakeServer) serve() {
	for {
		body, err := ReadMessage(f.in)
		if err != nil {
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		json.Unmarshal(body, &m)
		if m.Method == "" {
			f.replies <- body
			continue
		}
		f.mu.Lock()
		f.got = append(f.got, m.Method)
		f.mu.Unlock()
		reply := func(result string) {
			f.send(`{"jsonrpc":"2.0","id":` + string(m.ID) + `,"result":` + result + `}`)
		}
		switch m.Method {
		case "initialize":
			f.initializeParams = m.Params
			// Interleave garbage, a notification and a request of the
			// server's before answering: none may stall the client.
			f.send(`{not json`)
			f.send(`{"jsonrpc":"2.0","method":"window/logMessage","params":{"type":3,"message":"hi"}}`)
			f.send(`{"jsonrpc":"2.0","id":"s1","method":"workspace/configuration","params":{"items":[{},{}]}}`)
			f.send(`{"jsonrpc":"2.0","id":"s2","method":"custom/unknown","params":{}}`)
			reply(`{"capabilities":` + f.caps + `}`)
		case "textDocument/documentSymbol":
			if f.documentSymbols == nil {
				reply("null")
			} else {
				reply(f.documentSymbols(m.Params))
			}
		case "textDocument/documentHighlight":
			if f.documentHighlights == nil {
				reply("null")
			} else {
				reply(f.documentHighlights(m.Params))
			}
		case "textDocument/definition":
			if f.definition == nil {
				reply("null")
			} else if r := f.definition(m.Params); r != "" {
				reply(r)
			}
		case "textDocument/inlayHint":
			if f.inlayHints == nil {
				reply("null")
			} else {
				reply(f.inlayHints(m.Params))
			}
		case "textDocument/semanticTokens/full", "textDocument/semanticTokens/range":
			if f.semanticTokens == nil {
				reply("null")
			} else {
				reply(f.semanticTokens(m.Method, m.Params))
			}
		case "textDocument/documentLink":
			if f.documentLinks == nil {
				reply("null")
			} else {
				reply(f.documentLinks(m.Params))
			}
		case "documentLink/resolve":
			if f.documentLinkResolve == nil {
				reply("null")
			} else {
				reply(f.documentLinkResolve(m.Params))
			}
		case "textDocument/selectionRange":
			if f.selectionRanges == nil {
				reply("null")
			} else if r := f.selectionRanges(m.Params); r != "" {
				reply(r)
			} else {
				// An empty return asks for a JSON-RPC error, as a failing
				// server gives.
				f.send(`{"jsonrpc":"2.0","id":` + string(m.ID) + `,"error":{"code":-32801,"message":"no selection range"}}`)
			}
		case "textDocument/signatureHelp":
			if f.signatureHelp == nil {
				reply("null")
			} else {
				reply(f.signatureHelp(m.Params))
			}
		case "textDocument/completion":
			if f.completion == nil {
				reply("null")
			} else {
				reply(f.completion(m.Params))
			}
		case "completionItem/resolve":
			if f.completionItemResolve == nil {
				reply("null")
			} else {
				reply(f.completionItemResolve(m.Params))
			}
		case "textDocument/implementation", "textDocument/typeDefinition",
			"textDocument/prepareTypeHierarchy", "typeHierarchy/supertypes", "typeHierarchy/subtypes",
			"textDocument/prepareCallHierarchy",
			"callHierarchy/incomingCalls", "callHierarchy/outgoingCalls",
			"textDocument/formatting", "textDocument/rangeFormatting",
			"textDocument/codeAction", "codeAction/resolve", "workspace/executeCommand",
			"textDocument/prepareRename", "textDocument/rename",
			"textDocument/foldingRange", "workspace/symbol",
			"textDocument/diagnostic", "textDocument/references":
			if f.navigation == nil {
				reply("null")
			} else if r := f.navigation(m.Method, m.Params); r == "ERROR" {
				f.send(`{"jsonrpc":"2.0","id":` + string(m.ID) + `,"error":{"code":-32603,"message":"fake error"}}`)
			} else if r != "" {
				reply(r)
			}
		case "workspace/didChangeWatchedFiles":
			if f.watchedFiles != nil {
				f.watchedFiles(m.Params)
			}
		case "shutdown":
			reply("null")
		case "exit":
			f.out.(io.Closer).Close() // as a process's stdout closes
			return
		}
	}
}

func connect(t *testing.T, f *fakeServer, r io.Reader, w io.WriteCloser, onExit func(error)) *Client {
	return connectOpts(t, f, r, w, Options{RootPath: "/w", RootURI: "file:///w", Name: "w", Logf: t.Logf, OnExit: onExit})
}

func connectOpts(t *testing.T, f *fakeServer, r io.Reader, w io.WriteCloser, opts Options) *Client {
	t.Helper()
	go f.serve()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := Connect(ctx, r, w, opts)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing of the connection may outlive the test, as a reply logging
	// after it ended would.
	t.Cleanup(func() {
		c.Kill()
		r.(io.Closer).Close()
		<-c.Exited()
	})
	seen := map[string]bool{}
	for range 2 {
		var body json.RawMessage
		select {
		case body = <-f.replies:
		case <-ctx.Done():
			t.Fatal("server requests received no response")
		}
		var reply struct {
			ID     string          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &reply); err != nil {
			t.Fatal(err)
		}
		if seen[reply.ID] {
			t.Fatalf("duplicate response %s", body)
		}
		seen[reply.ID] = true
		switch reply.ID {
		case "s1":
			want := f.configWant
			if want == "" {
				want = "[null,null]"
			}
			if string(reply.Result) != want || reply.Error != nil {
				t.Fatalf("configuration reply: %s", body)
			}
		case "s2":
			if reply.Error == nil || reply.Error.Code != -32601 || reply.Result != nil {
				t.Fatalf("unknown-method reply: %s", body)
			}
		default:
			t.Fatalf("unexpected reply ID: %s", body)
		}
	}
	return c
}

func TestClientLifecycle(t *testing.T) {
	f, r, w := newFake(t)
	c := connect(t, f, r, w, nil)
	if c.Encoding() != UTF8 || !c.HasDefinition() {
		t.Errorf("encoding %q, definition %v", c.Encoding(), c.HasDefinition())
	}
	c.DidOpen("file:///w/a.go", "go", 1, "package a\n")
	c.DidChange("file:///w/a.go", 2, "package a // b\n")

	calls := 0
	f.definition = func(p json.RawMessage) string {
		calls++
		switch calls {
		case 1:
			return "null"
		case 2:
			return `{"uri":"file:///w/b.go","range":{"start":{"line":4,"character":5},"end":{"line":4,"character":6}}}`
		default:
			return `[{"targetUri":"file:///w/c.go","targetRange":{"start":{"line":0,"character":0},"end":{"line":0,"character":0}},"targetSelectionRange":{"start":{"line":7,"character":1},"end":{"line":7,"character":2}}},{"uri":"file:///w/d.go","range":{"start":{"line":0,"character":0},"end":{"line":0,"character":0}}}]`
		}
	}
	ctx := context.Background()
	locs, err := c.Definition(ctx, "file:///w/a.go", Position{0, 8})
	if err != nil || len(locs) != 0 {
		t.Errorf("null: %v %v", locs, err)
	}
	locs, err = c.Definition(ctx, "file:///w/a.go", Position{0, 8})
	if err != nil || len(locs) != 1 || locs[0].URI != "file:///w/b.go" {
		t.Errorf("one: %v %v", locs, err)
	}
	locs, err = c.Definition(ctx, "file:///w/a.go", Position{0, 8})
	if err != nil || len(locs) != 2 || locs[0].Range.Start.Line != 7 {
		t.Errorf("links: %v %v", locs, err)
	}
	c.DidClose("file:///w/a.go")
	c.Shutdown(time.Minute)
	select {
	case <-c.Exited():
	default:
		t.Error("not exited after shutdown")
	}
	want := []string{"initialize", "initialized", "textDocument/didOpen", "textDocument/didChange",
		"textDocument/definition", "textDocument/definition", "textDocument/definition", "textDocument/didClose", "shutdown", "exit"}
	got := f.methods()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("methods:\n got %v\nwant %v", got, want)
	}
}

func TestCanceledCall(t *testing.T) {
	f, r, w := newFake(t)
	arrived := make(chan struct{}, 1)
	f.definition = func(json.RawMessage) string { arrived <- struct{}{}; return "" } // never answers
	c := connect(t, f, r, w, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() {
		_, err := c.Definition(ctx, "file:///w/a.go", Position{})
		done <- err
	}()
	<-arrived
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	// $/cancelRequest went out, and the connection still works.
	f.definition = nil
	if _, err := c.Definition(context.Background(), "file:///w/a.go", Position{}); err != nil {
		t.Errorf("after cancel: %v", err)
	}
	if got := f.methods(); !strings.Contains(strings.Join(got, ","), "$/cancelRequest") {
		t.Errorf("no cancel sent: %v", got)
	}
}

func TestServerCrash(t *testing.T) {
	f, r, w := newFake(t)
	exited := make(chan error, 1)
	f.definition = func(json.RawMessage) string {
		f.out.(*io.PipeWriter).Close() // the server dies mid-request
		return ""
	}
	c := connect(t, f, r, w, func(err error) { exited <- err })
	if _, err := c.Definition(context.Background(), "file:///w/a.go", Position{}); err == nil {
		t.Error("call to a dead server succeeded")
	}
	if err := <-exited; err == nil {
		t.Error("OnExit without a reason")
	}
	if _, err := c.Definition(context.Background(), "file:///w/a.go", Position{}); !errors.Is(err, ErrClosed) {
		t.Errorf("after crash: %v", err)
	}
}

func TestDefaultEncodingAndNoSync(t *testing.T) {
	f, r, w := newFake(t)
	f.caps = `{"textDocumentSync":0}`
	c := connect(t, f, r, w, nil)
	if c.Encoding() != UTF16 || c.HasDefinition() {
		t.Errorf("encoding %q, definition %v", c.Encoding(), c.HasDefinition())
	}
	c.DidOpen("file:///w/a.go", "go", 1, "x")
	c.DidChange("file:///w/a.go", 2, "y")
	c.Shutdown(time.Minute)
	for _, m := range f.methods() {
		if strings.HasPrefix(m, "textDocument/did") {
			t.Errorf("sent %s with sync none", m)
		}
	}
}

func TestParseHover(t *testing.T) {
	for raw, want := range map[string]string{
		`null`: "",
		`{"contents":{"kind":"markdown","value":"**x** int"}}`:       "**x** int",
		`{"contents":{"kind":"plaintext","value":"a*b"}}`:            "```text\na*b\n```",
		`{"contents":"just text"}`:                                   "just text",
		`{"contents":{"language":"go","value":"func F()"}}`:          "```go\nfunc F()\n```",
		`{"contents":["doc",{"language":"go","value":"var v int"}]}`: "doc\n\n---\n\n```go\nvar v int\n```",
		`{"contents":[]}`: "",
	} {
		got, _, err := ParseHover(json.RawMessage(raw))
		if err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", raw, got, err, want)
		}
	}
	_, r, _ := ParseHover(json.RawMessage(`{"contents":"x","range":{"start":{"line":1,"character":2},"end":{"line":1,"character":4}}}`))
	if r == nil || r.End.Character != 4 {
		t.Errorf("range %v", r)
	}
	if _, _, err := ParseHover(json.RawMessage(`{"contents":5}`)); err == nil {
		t.Error("bad contents accepted")
	}
}

func TestSignatureHelp(t *testing.T) {
	f, r, w := newFake(t)
	f.caps = `{"signatureHelpProvider":{"triggerCharacters":["(",","]},"positionEncoding":"utf-16"}`
	f.signatureHelp = func(p json.RawMessage) string {
		var pp struct {
			TextDocument struct{ URI string } `json:"textDocument"`
			Position     Position             `json:"position"`
		}
		json.Unmarshal(p, &pp)
		if pp.TextDocument.URI != "file:///w/a.go" || pp.Position.Line != 2 || pp.Position.Character != 8 {
			t.Errorf("signatureHelp params: %s", p)
		}
		return `{"signatures":[` +
			`{"label":"greet(n int, s string) int","documentation":{"kind":"markdown","value":"Greets."},` +
			`"parameters":[{"label":"n int","documentation":"The count."},{"label":[13,21]}]},` +
			`{"label":"greet()","parameters":[]}],` +
			`"activeSignature":0,"activeParameter":1}`
	}
	c := connect(t, f, r, w, nil)
	if !c.HasSignatureHelp() {
		t.Fatal("capability not read")
	}
	help, err := c.SignatureHelp(context.Background(), "file:///w/a.go", Position{2, 8})
	if err != nil {
		t.Fatal(err)
	}
	if help == nil || len(help.Signatures) != 2 {
		t.Fatalf("help = %+v", help)
	}
	sig := help.Signatures[0]
	if sig.Label != "greet(n int, s string) int" || sig.Documentation != "Greets." {
		t.Errorf("signature = %+v", sig)
	}
	if len(sig.Parameters) != 2 || sig.Parameters[0].Documentation != "The count." {
		t.Errorf("parameters = %+v", sig.Parameters)
	}
	lo, hi := sig.Parameters[0].ParamBounds(sig.Label)
	if got := sig.Label[lo:hi]; got != "n int" {
		t.Errorf("string label bounds = %q", got)
	}
	lo, hi = sig.Parameters[1].ParamBounds(sig.Label)
	if got := sig.Label[lo:hi]; got != "s string" {
		t.Errorf("offset label bounds = %q", got)
	}
	if help.ActiveSignature == nil || *help.ActiveSignature != 0 || help.ActiveParameter == nil || *help.ActiveParameter != 1 {
		t.Errorf("actives = %+v", help)
	}

	// A server that does not answer signature help reports no capability.
	f2, r2, w2 := newFake(t)
	c2 := connect(t, f2, r2, w2, nil)
	if c2.HasSignatureHelp() {
		t.Error("capability read of a server without it")
	}
	help, err = c2.SignatureHelp(context.Background(), "file:///w/a.go", Position{2, 8})
	if err == nil || help != nil {
		t.Errorf("unsupported result: %v %v", help, err)
	}
}

func TestSemanticTokens(t *testing.T) {
	f, r, w := newFake(t)
	f.caps = `{"positionEncoding":"utf-8","textDocumentSync":{"openClose":true,"change":2},` +
		`"definitionProvider":true,` +
		`"semanticTokensProvider":{"legend":{"tokenTypes":["namespace","variable","type","function","keyword","string"],"tokenModifiers":["declaration","readonly"]},"full":true,"range":true}}`
	var gotRange bool
	f.semanticTokens = func(method string, p json.RawMessage) string {
		if method == "textDocument/semanticTokens/range" {
			var pp struct {
				Range Range `json:"range"`
			}
			json.Unmarshal(p, &pp)
			gotRange = pp.Range.Start.Line == 2 && pp.Range.End.Line == 5
			return `{"data":[0,0,1,0,0]}`
		}
		return `{"data":[0,0,3,1,0, 1,4,4,3,0, 0,5,1,4,0]}`
	}
	c := connect(t, f, r, w, nil)
	if !c.HasSemanticTokens() || !c.SemanticTokensFull() || !c.SemanticTokensRange() {
		t.Fatal("capability not read")
	}
	if got := c.SemanticTokenTypes(); len(got) != 6 || got[3] != "function" {
		t.Fatalf("legend: %v", got)
	}
	if got := c.SemanticTokenModifiers(); len(got) != 2 || got[1] != "readonly" {
		t.Fatalf("modifiers: %v", got)
	}
	// With both kinds offered, a windowed ask takes the range method and
	// a whole-document ask the full one.
	rng, err := c.SemanticTokens(context.Background(), "file:///w/a.go", 2, 4)
	if err != nil || !gotRange || len(rng.Data) != 5 {
		t.Fatalf("range: %v err=%v", rng.Data, err)
	}
	full, err := c.SemanticTokens(context.Background(), "file:///w/a.go", -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	want := []uint32{0, 0, 3, 1, 0, 1, 4, 4, 3, 0, 0, 5, 1, 4, 0}
	if len(full.Data) != len(want) {
		t.Fatalf("data: %v", full.Data)
	}
	for i := range want {
		if full.Data[i] != want[i] {
			t.Fatalf("data[%d] = %d, want %v", i, full.Data[i], want)
		}
	}

	// The capability is what a server without it answers: neither kind.
	f2, r2, w2 := newFake(t)
	c2 := connect(t, f2, r2, w2, nil)
	if c2.HasSemanticTokens() || len(c2.SemanticTokenTypes()) != 0 {
		t.Error("capability read of a server without it")
	}
	if _, err := c2.SemanticTokens(context.Background(), "file:///w/a.go", -1, -1); err == nil {
		t.Error("request succeeded without the capability")
	}
}

func TestSemanticTokensPartialCapability(t *testing.T) {
	// A server answering only range requests takes the range method for
	// windowed asks and reports no full-document support.
	f, r, w := newFake(t)
	f.caps = `{"definitionProvider":true,"semanticTokensProvider":{"legend":{"tokenTypes":["variable"],"tokenModifiers":[]},"range":true}}`
	var method string
	f.semanticTokens = func(m string, p json.RawMessage) string {
		method = m
		return `{"data":[]}`
	}
	c := connect(t, f, r, w, nil)
	if !c.HasSemanticTokens() || c.SemanticTokensFull() || !c.SemanticTokensRange() {
		t.Fatal("capability not read")
	}
	if _, err := c.SemanticTokens(context.Background(), "file:///w/a.go", -1, -1); err == nil || method != "" {
		t.Fatalf("whole-document request sent to range-only server: %v %s", err, method)
	}
	if _, err := c.SemanticTokens(context.Background(), "file:///w/a.go", 0, 4); err != nil {
		t.Fatal(err)
	}
	if method != "textDocument/semanticTokens/range" {
		t.Fatalf("method = %s", method)
	}
}

func TestWorkspaceFolderParamsUseEveryRoot(t *testing.T) {
	opts := Options{
		RootURI: "file:///first",
		WorkspaceFolders: []WorkspaceFolder{
			{URI: "file:///first", Name: "First"},
			{URI: "file:///second", Name: "Second"},
		},
	}
	got := workspaceFolderParams(opts)
	if len(got) != 2 || got[0]["uri"] != "file:///first" || got[1]["uri"] != "file:///second" || got[1]["name"] != "Second" {
		t.Fatalf("workspace folders: %#v", got)
	}
	h := (*handler)(&Client{opts: opts})
	reply, err := h.Handle(context.Background(), "workspace/workspaceFolders", nil)
	if err != nil {
		t.Fatal(err)
	}
	folders, ok := reply.([]map[string]any)
	if !ok || len(folders) != 2 {
		t.Fatalf("server-facing workspace folders: %#v", reply)
	}
}

type blockingWriter struct {
	started chan struct{}
	unblock chan struct{}
	once    sync.Once
}

func (w *blockingWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.unblock
	return len(p), nil
}

type funcHandler struct {
	handle func(ctx context.Context, method string, params json.RawMessage) (any, error)
}

func (h funcHandler) Handle(ctx context.Context, method string, params json.RawMessage) (any, error) {
	return h.handle(ctx, method, params)
}

func (funcHandler) Notify(string, json.RawMessage) {}

func TestConnShutdownCancelsBlockedServeAndClosesDone(t *testing.T) {
	bw := &blockingWriter{
		started: make(chan struct{}),
		unblock: make(chan struct{}),
	}
	t.Cleanup(func() { close(bw.unblock) })

	inBlockedHandle := make(chan struct{})
	h := funcHandler{
		handle: func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
			if method == "test/blockHandler" {
				close(inBlockedHandle)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return "ok", nil
		},
	}

	pr, pw := io.Pipe()
	conn := NewConn(bw, h, nil)
	runDone := make(chan error, 1)
	go func() {
		runDone <- conn.Run(pr)
	}()

	if err := WriteMessage(pw, []byte(`{"jsonrpc":"2.0","id":1,"method":"test/reply"}`)); err != nil {
		t.Fatal(err)
	}
	if err := WriteMessage(pw, []byte(`{"jsonrpc":"2.0","id":2,"method":"test/blockHandler"}`)); err != nil {
		t.Fatal(err)
	}

	select {
	case <-bw.started:
	case <-time.After(time.Second):
		t.Fatal("reply write never started")
	}
	select {
	case <-inBlockedHandle:
	case <-time.After(time.Second):
		t.Fatal("blocking handler never started")
	}

	// EOF on the read stream while a serve reply is blocked on Write and
	// another handler is waiting on its context.
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case <-conn.Done():
	case <-time.After(time.Second):
		t.Fatal("conn.Done did not close while serve was blocked")
	}
	select {
	case err := <-runDone:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("Run returned %v, want ErrClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("conn.Run did not return after conn.Done closed")
	}
}

func TestSetDiagnosticsHandlerReentrant(t *testing.T) {
	c := &Client{}
	h := (*handler)(c)
	h.Notify("textDocument/publishDiagnostics", json.RawMessage(`{"uri":"file:///workspace/main.go","diagnostics":[{"message":"early"}]}`))

	called := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		c.SetDiagnosticsHandler(func(_ string, _ *int, _ []Diagnostic) {
			c.SetDiagnosticsHandler(nil)
			called <- struct{}{}
		})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("SetDiagnosticsHandler deadlocked on reentrant call")
	}
	select {
	case <-called:
	default:
		t.Fatal("early diagnostics callback was not invoked")
	}
}
