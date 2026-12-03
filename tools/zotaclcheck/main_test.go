package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeRegistry is the smallest OCI registry that has zot's access control: a
// repository under seed-test-acl/ may be read and created, nothing is ever
// deleted, and every other repository refuses a push. What it stores is kept in
// memory, so verify can read back what acl pushed.
type fakeRegistry struct {
	mu        sync.Mutex
	manifests map[string]string // "repo:tag" -> digest
	// Knobs, each one a way a registry can be wrong.
	location    string // Location header of an upload; "" is the relative default
	blobPut     int    // status of the blob PUT; 0 is 201
	allowDelete bool   // a registry that forgot the delete rule
	allowAll    bool   // a registry that forgot the create rule
}

func newFake() *fakeRegistry { return &fakeRegistry{manifests: map[string]string{}} }

func (f *fakeRegistry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/v2/")
	writable := f.allowAll || strings.HasPrefix(p, "seed-test-acl/")
	switch {
	case r.URL.Path == "/v2/":
		w.WriteHeader(200)
	case r.Method == "DELETE":
		if f.allowDelete {
			w.WriteHeader(202)
			return
		}
		w.WriteHeader(403)
	case strings.Contains(p, "/blobs/uploads/") && r.Method == "POST":
		if !writable {
			w.WriteHeader(403)
			return
		}
		loc := f.location
		if loc == "" {
			loc = "/v2/" + p + "u1"
		}
		w.Header().Set("Location", loc)
		w.WriteHeader(202)
	case strings.Contains(p, "/blobs/uploads/") && r.Method == "PUT":
		if f.blobPut != 0 {
			w.WriteHeader(f.blobPut)
			return
		}
		w.WriteHeader(201)
	case strings.Contains(p, "/manifests/") && r.Method == "PUT":
		repo, tag, _ := strings.Cut(p, "/manifests/")
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(r.Body)
		f.manifests[repo+":"+tag] = sum(buf.Bytes())
		w.WriteHeader(201)
	case strings.Contains(p, "/manifests/"):
		repo, tag, _ := strings.Cut(p, "/manifests/")
		if strings.HasPrefix(repo, "other/") {
			w.WriteHeader(403)
			return
		}
		d, ok := f.manifests[repo+":"+tag]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Docker-Content-Digest", d)
		w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(200)
	default:
		w.WriteHeader(404)
	}
}

func hostOf(s *httptest.Server) string { return strings.TrimPrefix(s.URL, "http://") }

func exec(t *testing.T, args ...string) (int, string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%v panicked: %v", args, r)
		}
	}()
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut)
	return code, out.String() + errOut.String()
}

func TestACLPassesAgainstAnAccessControlledRegistry(t *testing.T) {
	for name, loc := range map[string]string{
		"relative location":     "",
		"location with a query": "/v2/seed-test-acl/x/blobs/uploads/u1?_state=abc",
		"absolute location":     "ABSOLUTE",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			s := httptest.NewServer(f)
			defer s.Close()
			f.location = loc
			if loc == "ABSOLUTE" {
				f.location = s.URL + "/v2/seed-test-acl/x/blobs/uploads/u1"
			}
			code, out := exec(t, "acl", hostOf(s))
			if code != 0 || strings.Contains(out, "FAIL") {
				t.Fatalf("exit %d\n%s", code, out)
			}
			for _, want := range []string{
				"PASS  ping /v2/",
				"PASS  push seed-test-acl/x:t1  201",
				"PASS  read seed-test-acl/x:t1",
				"INFO  re-push (same tag, changed content)",
				"PASS  delete seed-test-acl/x refused",
				"PASS  delete by tag refused",
				"PASS  push go-zpkg/packages/x refused  403",
				"PASS  push other/x refused  403",
				"PASS  read other/x refused  403",
				"PASS  missing manifest go-zpkg/packages -> 404 promptly  404 in",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

func TestACLFailsWhenTheRulesAreMissing(t *testing.T) {
	for name, set := range map[string]func(*fakeRegistry){
		"delete allowed":            func(f *fakeRegistry) { f.allowDelete = true },
		"create allowed everywhere": func(f *fakeRegistry) { f.allowAll = true },
		"blob upload fails":         func(f *fakeRegistry) { f.blobPut = 500 },
		"unusable location":         func(f *fakeRegistry) { f.location = "%zz" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			set(f)
			s := httptest.NewServer(f)
			defer s.Close()
			code, out := exec(t, "acl", hostOf(s))
			if code != 1 || !strings.Contains(out, "FAIL") {
				t.Fatalf("exit %d, want 1 with a FAIL line\n%s", code, out)
			}
		})
	}
}

func TestACLWithNoRegistryFailsEveryCheck(t *testing.T) {
	s := httptest.NewServer(newFake())
	host := hostOf(s)
	s.Close() // nothing listens any more
	for _, h := range []string{host, "bad host"} {
		code, out := exec(t, "acl", h)
		if code != 1 || !strings.Contains(out, "FAIL  ping /v2/") {
			t.Errorf("host %q: exit %d\n%s", h, code, out)
		}
	}
}

func TestVerify(t *testing.T) {
	f := newFake()
	s := httptest.NewServer(f)
	defer s.Close()
	host := hostOf(s)
	if code, out := exec(t, "acl", host); code != 0 {
		t.Fatalf("seeding the registry: %d\n%s", code, out)
	}
	good := f.manifests["seed-test-acl/x:t1"]
	write := func(s string) string {
		p := filepath.Join(t.TempDir(), "manifest.tsv")
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	code, out := exec(t, "verify", host, write("seed-test-acl/x\tt1\t"+good+"\n"))
	if code != 0 || !strings.Contains(out, "verified 1 lines, 0 bad") {
		t.Errorf("a matching line: exit %d\n%s", code, out)
	}
	for name, c := range map[string]struct{ file, want string }{
		"short line":       {"seed-test-acl/x\tt1\n", "BAD LINE"},
		"unparsable ref":   {"Not A Repo\tt1\t" + good + "\n", "REF"},
		"other digest":     {"seed-test-acl/x\tt1\tsha256:" + strings.Repeat("0", 64) + "\n", "MISMATCH seed-test-acl/x:t1"},
		"missing manifest": {"seed-test-acl/x\tnope\t" + good + "\n", "MISMATCH seed-test-acl/x:nope"},
	} {
		code, out := exec(t, "verify", host, write(c.file))
		if code != 1 || !strings.Contains(out, c.want) || !strings.Contains(out, "bad") {
			t.Errorf("%s: exit %d, want 1 and %q\n%s", name, code, c.want, out)
		}
	}
	code, out = exec(t, "verify", host, filepath.Join(t.TempDir(), "absent"))
	if code != 1 || !strings.Contains(out, "no such file") || strings.Contains(out, "verified") || strings.Contains(out, "BAD LINE") {
		t.Errorf("an unreadable file: exit %d, want 1 naming the file error and checking nothing\n%s", code, out)
	}
}

// A request that cannot be made or sent is status 0, never a panic: the checks
// then fail by name instead of the whole run dying.
func TestUnsendableRequestsAreStatusZero(t *testing.T) {
	closed := httptest.NewServer(newFake())
	closedURL := closed.URL
	closed.Close()
	f := newFake()
	f.location = "%zz"
	bad := httptest.NewServer(f)
	defer bad.Close()
	for name, call := range map[string]func(p *prober) (int, string){
		"malformed URL": func(p *prober) (int, string) {
			st, hd, _ := p.do("GET", "http://bad host/v2/", "", nil)
			return st, headerNote(hd)
		},
		"connection refused": func(p *prober) (int, string) {
			st, hd, _ := p.do("GET", closedURL+"/v2/", "", nil)
			return st, headerNote(hd)
		},
		"unparsable upload location": func(p *prober) (int, string) {
			st, dg := p.push(bad.URL, "seed-test-acl/x", "t1", "one")
			return st, dg
		},
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panicked: %v", name, r)
				}
			}()
			if st, extra := call(newProber(&bytes.Buffer{})); st != 0 || extra != "" {
				t.Errorf("%s: status %d, extra %q, want 0 and nothing", name, st, extra)
			}
		}()
	}
}

func headerNote(h http.Header) string {
	if h != nil {
		return "headers"
	}
	return ""
}

// A redirect is an answer, not something to follow: following one could turn a
// refusal into a read from another host.
func TestARedirectIsReportedNotFollowed(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer s.Close()
	if st := newProber(&bytes.Buffer{}).status("GET", s.URL+"/v2/", ""); st != http.StatusFound {
		t.Errorf("status %d, want 302", st)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{{}, {"acl"}, {"acl", "a", "b"}, {"verify", "a"}, {"nope"}} {
		code, _ := exec(t, args...)
		if args == nil || len(args) == 0 {
			// The bare command prints its help and succeeds.
			if code != 0 {
				t.Errorf("no arguments: exit %d, want 0", code)
			}
			continue
		}
		if code != 1 {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
	}
}

func TestMainExitsWithTheRunStatus(t *testing.T) {
	old, oldArgs := osExit, os.Args
	defer func() { osExit, os.Args = old, oldArgs }()
	got := -1
	osExit = func(c int) { got = c }
	os.Args = []string{"zotaclcheck", "acl"}
	main()
	if got != 1 {
		t.Errorf("main exited %d, want 1 for a missing argument", got)
	}
}
