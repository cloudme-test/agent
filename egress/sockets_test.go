package egress

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "go.cloud.me/test-agent"

// opens says what opens a socket, or asks the system for an address, by the import
// path of its package. A name that ends in * stands for all that begin so.
var opens = map[string][]string{
	"net":                              {"Dial*", "Listen*", "Lookup*", "Resolve*", "Dialer", "Resolver", "DefaultResolver"},
	"syscall":                          {"Socket"},
	"golang.org/x/sys/unix":            {"Socket"},
	"golang.org/x/net/icmp":            {"ListenPacket"},
	"crypto/tls":                       {"Dial*", "Listen", "Dialer"},
	"net/http":                         {"Get", "Head", "Post", "PostForm", "DefaultClient", "DefaultTransport", "ListenAndServe*"},
	"github.com/quic-go/quic-go":       {"DialAddr*", "Listen*"},
	"github.com/quic-go/quic-go/http3": {"ListenAndServe*"},
	"github.com/miekg/dns":             {"Dial*", "Exchange*", "ListenAndServe*"},
	"os/exec":                          {"Command*"}, // a program of its own has sockets of its own
}

// needs says which field a value of these types must be given: without it the
// library opens its sockets by itself.
var needs = map[string]map[string]string{
	"net/http":                         {"Transport": "DialContext", "Client": "Transport"},
	"github.com/quic-go/quic-go":       {"Transport": "Conn"},
	"github.com/quic-go/quic-go/http3": {"Transport": "Dial"},
	"github.com/miekg/dns":             {"Client": "Dialer"},
	"github.com/coder/websocket":       {"DialOptions": "HTTPClient"},
}

// sockets lists what in f opens a socket, as "net.Dialer" or
// "http.Transport without DialContext".
func sockets(f *ast.File) (out []string) {
	names := map[string]string{} // the package's name in this file: its path
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		name := path.Base(p)
		if name == "quic-go" {
			name = "quic"
		}
		if im.Name != nil {
			name = im.Name.Name
		}
		if (name == "." || name == "_") && (opens[p] != nil || needs[p] != nil) && name == "." {
			out = append(out, "the import of "+p+" without a name")
		}
		names[name] = p
	}
	ref := func(e ast.Expr) (pkg, name string) {
		s, ok := e.(*ast.SelectorExpr)
		if !ok {
			return "", ""
		}
		id, ok := s.X.(*ast.Ident)
		if !ok || names[id.Name] == "" {
			return "", ""
		}
		return names[id.Name], s.Sel.Name
	}
	pointer := map[ast.Expr]bool{} // the T of *T: a type somebody else fills
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.StarExpr:
			pointer[n.X] = true
		case *ast.CompositeLit:
			pkg, name := ref(n.Type)
			field := needs[pkg][name]
			if field == "" {
				break
			}
			given := slices.ContainsFunc(n.Elts, func(e ast.Expr) bool {
				kv, ok := e.(*ast.KeyValueExpr)
				if !ok {
					return false
				}
				id, ok := kv.Key.(*ast.Ident)
				return ok && id.Name == field
			})
			if !given {
				out = append(out, path.Base(pkg)+"."+name+" without "+field)
			}
		case *ast.SelectorExpr:
			pkg, name := ref(n)
			if pointer[n] || pkg == "" {
				break
			}
			if slices.ContainsFunc(opens[pkg], func(o string) bool {
				o, all := strings.CutSuffix(o, "*")
				return name == o || all && strings.HasPrefix(name, o)
			}) {
				out = append(out, path.Base(pkg)+"."+name)
			}
		}
		return true
	})
	return out
}

// program lists the files of the macOS program: those of its main package and of
// every package of this module it is made of.
func program(t *testing.T) (files []string) {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled, ctx.BuildTags = "darwin", "arm64", false, []string{"http3"}
	seen := map[string]bool{}
	var add func(pkg string)
	add = func(pkg string) {
		if seen[pkg] {
			return
		}
		seen[pkg] = true
		dir := strings.TrimPrefix(strings.TrimPrefix(pkg, module), "/")
		p, err := ctx.ImportDir(filepath.Join(root, dir), 0)
		if err != nil {
			t.Fatalf("%s: %v", pkg, err)
		}
		for _, f := range p.GoFiles {
			files = append(files, path.Join(filepath.ToSlash(dir), f))
		}
		for _, im := range p.Imports {
			if im == module || strings.HasPrefix(im, module+"/") {
				add(im)
			}
		}
	}
	add(module + "/cmd/cloudme-test-agent")
	slices.Sort(files)
	return files
}

// harmless are the places that open nothing to the network, each with its reason.
var harmless = map[string]string{
	"probe/icmpx/sock_darwin.go: unix.Socket":                    "bound right after it is made (Bind); TestTheICMPSocketIsBound",
	"probe/lookup_darwin.go: net.Resolver":                       "only without the option, and its Dial is this package's",
	"cmd/cloudme-test-agent/nameservers.go: net.DefaultResolver": "never on macOS, and its Dial connects by this package",
	"nameservers/nameservers.go: net.Resolver":                   "its Dial is the Keeper's, which connects by this package",
	"probe/httpprobe/call_h3.go: http3.Transport without Dial":   "it is given a connection that is made already (quicx)",
	"probe/rxstamp/hold.go: net.ListenUDP":                       "on the loopback address, and never on macOS",
	"runtime/upgrade/upgrader.go: exec.CommandContext":           "the new program asked for its version: it opens none",
	"runtime/upgrade/upgrader.go: http.Client without Transport": "a default for tests; the agent gives its own client",
	"runtime/upgrade/upgrader.go: http.DefaultTransport":         "only its settings: the copy connects by guardedDial",
}

// TestEverySocketGoesThroughHere reads the source of the macOS program: a socket
// opened anywhere but in this package would go through the VPN although the owner
// chose the line, and nobody would notice before the center does.
func TestEverySocketGoesThroughHere(t *testing.T) {
	files := program(t)
	if len(files) < 80 {
		t.Fatalf("only %d files: this is not the whole program", len(files))
	}
	found := map[string]bool{}
	for _, name := range files {
		if strings.HasPrefix(name, "egress/") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sockets(f) {
			at := name + ": " + s
			found[at] = true
			if harmless[at] == "" {
				t.Errorf("%s: use package egress", at)
			}
		}
	}
	for at := range harmless {
		if !found[at] {
			t.Errorf("%s is not there any more: take it from harmless", at)
		}
	}
}

// TestSocketsAreFound: the reader above notices each way to open a socket, also
// under another name of the package, and leaves alone what only passes one on.
func TestSocketsAreFound(t *testing.T) {
	for src, want := range map[string]string{
		`import "net"; var c, _ = net.Dial("tcp", "x")`:                                    "net.Dial",
		`import n "net"; var c, _ = n.DialTimeout("tcp", "x", 1)`:                          "net.DialTimeout",
		`import "net"; func f() { var d net.Dialer; d.Dial("tcp", "x") }`:                  "net.Dialer",
		`import "net"; var d = &net.Dialer{}`:                                              "net.Dialer",
		`import "net"; var d = new(net.Dialer)`:                                            "net.Dialer",
		`import "net"; var u, _ = net.ListenUDP("udp", nil)`:                               "net.ListenUDP",
		`import "net"; var l net.ListenConfig`:                                             "net.ListenConfig",
		`import "net"; var r = net.DefaultResolver`:                                        "net.DefaultResolver",
		`import "net"; var a, _ = net.LookupHost("x")`:                                     "net.LookupHost",
		`import "net"; var a, _ = net.ResolveUDPAddr("udp", "x")`:                          "net.ResolveUDPAddr",
		`import "syscall"; var s, _ = syscall.Socket(1, 2, 3)`:                             "syscall.Socket",
		`import "golang.org/x/sys/unix"; var s, _ = unix.Socket(1, 2, 3)`:                  "unix.Socket",
		`import "golang.org/x/net/icmp"; var c, _ = icmp.ListenPacket("udp4", "")`:         "icmp.ListenPacket",
		`import "net/http"; var r, _ = http.Get("x")`:                                      "http.Get",
		`import "net/http"; var c = http.DefaultClient`:                                    "http.DefaultClient",
		`import "net/http"; var c = &http.Client{Timeout: 1}`:                              "http.Client without Transport",
		`import "net/http"; var t = &http.Transport{}`:                                     "http.Transport without DialContext",
		`import "github.com/quic-go/quic-go"; var c, _ = quic.DialAddr(nil, "", nil, nil)`: "quic-go.DialAddr",
		`import "github.com/quic-go/quic-go/http3"; var t = &http3.Transport{}`:            "http3.Transport without Dial",
		`import "github.com/miekg/dns"; var r, _ = dns.Exchange(nil, "")`:                  "dns.Exchange",
		`import "github.com/miekg/dns"; var c = &dns.Client{Net: "udp"}`:                   "dns.Client without Dialer",
		`import "github.com/coder/websocket"; var o = &websocket.DialOptions{}`:            "websocket.DialOptions without HTTPClient",
		`import "crypto/tls"; var c, _ = tls.Dial("tcp", "x", nil)`:                        "tls.Dial",
		`import "os/exec"; var c = exec.Command("curl")`:                                   "exec.Command",
		`import . "net"; var c, _ = Dial("tcp", "x")`:                                      "the import of net without a name",

		`import "net"; func f(d *net.Dialer, r *net.Resolver) net.Conn { return nil }`: "",
		`import "net/http"; var c = &http.Client{Transport: nil}`:                      "",
		`import "net/http"; var t = &http.Transport{DialContext: nil}`:                 "",
		`import "github.com/miekg/dns"; var c = &dns.Client{Dialer: nil}`:              "",
		`import "net"; var a = net.JoinHostPort("a", "1")`:                             "",
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x; "+src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if got := strings.Join(sockets(f), ", "); got != want {
			t.Errorf("%s\n\tgives %q, want %q", src, got, want)
		}
	}
	if os.Getenv("CMT_SHOW_SOCKETS") != "" { // the lists above, as they would have to be
		for _, name := range program(t) {
			f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range sockets(f) {
				fmt.Printf("%s: %s\n", name, s)
			}
		}
	}
}
