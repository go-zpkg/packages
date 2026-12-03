// zotaclcheck proves a zot registry's accessControl (the seed registries on
// the LAN, go-zpkg/packages#554) and re-verifies a seed manifest against it.
//
//	zotaclcheck acl <host:port>
//	zotaclcheck verify <host:port> <manifest-file>
//
// It lives in its own module, like the other tools/, because regclient is a
// dependency nothing else in the repository needs.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/regclient/regclient"
	"github.com/regclient/regclient/config"
	"github.com/regclient/regclient/types/ref"
	"github.com/spf13/cobra"
)

var osExit = os.Exit

func main() { osExit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	cmd := RootCmd()
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	if err := cmd.Execute(); err != nil {
		return 1
	}
	return 0
}

// RootCmd builds the command; tests drive it with SetArgs, SetOut and SetErr.
func RootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:          "zotaclcheck",
		Short:        "prove a zot registry's access control and re-verify a seed manifest",
		SilenceUsage: true,
	}
	root.AddCommand(&cobra.Command{
		Use:   "acl <host:port>",
		Short: "read and create allowed under seed-test-acl/, delete and go-zpkg/ pushes refused, a missing manifest is a prompt 404",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p := newProber(cmd.OutOrStdout())
			p.acl(args[0])
			return p.verdict()
		},
	}, &cobra.Command{
		Use:   "verify <host:port> <manifest-file>",
		Short: "check that every `repo<TAB>tag<TAB>digest` line of the file is what the registry serves",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			p := newProber(cmd.OutOrStdout())
			if err := p.verify(args[0], args[1]); err != nil {
				return err
			}
			return p.verdict()
		},
	})
	return root
}

type prober struct {
	out    io.Writer
	client *http.Client
	failed bool
}

func newProber(out io.Writer) *prober {
	return &prober{out: out, client: &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (p *prober) verdict() error {
	if p.failed {
		return errors.New("a check failed")
	}
	return nil
}

func (p *prober) check(name string, ok bool, detail string) {
	v := "PASS"
	if !ok {
		v = "FAIL"
		p.failed = true
	}
	fmt.Fprintf(p.out, "%s  %s  %s\n", v, name, detail)
}

// do sends one request and returns its status (0 when none was obtained), its
// headers and how long it took.
func (p *prober) do(method, rawURL, ctype string, body []byte) (int, http.Header, time.Duration) {
	t := time.Now()
	req, err := http.NewRequest(method, rawURL, bytes.NewReader(body))
	if err != nil {
		return 0, nil, time.Since(t)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, nil, time.Since(t)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, resp.Header, time.Since(t)
}

func (p *prober) status(method, rawURL, ctype string) int {
	st, _, _ := p.do(method, rawURL, ctype, nil)
	return st
}

func sum(b []byte) string { h := sha256.Sum256(b); return "sha256:" + hex.EncodeToString(h[:]) }

// push uploads an empty-config artifact manifest tagged tag into repo and
// returns the HTTP status of the step that ended it (the manifest PUT when all
// went well) and the manifest digest.
func (p *prober) push(base, repo, tag, marker string) (int, string) {
	cfg := []byte("{}")
	st, hd, _ := p.do("POST", base+"/v2/"+repo+"/blobs/uploads/", "", nil)
	if st != 202 {
		return st, ""
	}
	bu, _ := url.Parse(base)
	u, err := bu.Parse(hd.Get("Location"))
	if err != nil {
		return 0, ""
	}
	q := u.Query()
	q.Set("digest", sum(cfg))
	u.RawQuery = q.Encode()
	if st, _, _ = p.do("PUT", u.String(), "application/octet-stream", cfg); st != 201 {
		return st, ""
	}
	m := []byte(fmt.Sprintf(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","artifactType":"application/vnd.test+json","config":{"mediaType":"application/vnd.oci.empty.v1+json","digest":"%s","size":2},"layers":[{"mediaType":"application/vnd.oci.empty.v1+json","digest":"%s","size":2}],"annotations":{"test":"%s"}}`, sum(cfg), sum(cfg), marker))
	st, _, _ = p.do("PUT", base+"/v2/"+repo+"/manifests/"+tag, "application/vnd.oci.image.manifest.v1+json", m)
	return st, sum(m)
}

func refused(st int) bool { return st == 401 || st == 403 }

func (p *prober) acl(host string) {
	base := "http://" + host
	const ctype = "application/vnd.oci.image.manifest.v1+json"
	p.check("ping /v2/", p.status("GET", base+"/v2/", "") == 200, "")

	st, dg := p.push(base, "seed-test-acl/x", "t1", "one")
	p.check("push seed-test-acl/x:t1", st == 201, fmt.Sprint(st))
	p.check("read seed-test-acl/x:t1", p.status("GET", base+"/v2/seed-test-acl/x/manifests/t1", ctype) == 200, "")
	st, _ = p.push(base, "seed-test-acl/x", "t1", "two")
	fmt.Fprintf(p.out, "INFO  re-push (same tag, changed content) seed-test-acl/x:t1 -> %d (update on an existing tag)\n", st)
	st, _ = p.push(base, "seed-test-acl/x", "t1", "one")
	fmt.Fprintf(p.out, "INFO  re-push (same tag, SAME content) seed-test-acl/x:t1 -> %d\n", st)
	p.check("delete seed-test-acl/x refused", refused(p.status("DELETE", base+"/v2/seed-test-acl/x/manifests/"+dg, "")), "")
	p.check("delete by tag refused", refused(p.status("DELETE", base+"/v2/seed-test-acl/x/manifests/t1", "")), "")

	st, _ = p.push(base, "go-zpkg/packages/x", "t1", "one")
	p.check("push go-zpkg/packages/x refused", refused(st), fmt.Sprint(st))
	st, _ = p.push(base, "other/x", "t1", "one")
	p.check("push other/x refused", refused(st), fmt.Sprint(st))
	st = p.status("GET", base+"/v2/other/x/manifests/t1", "")
	p.check("read other/x refused", refused(st) || st == 404, fmt.Sprint(st))

	st, _, d := p.do("GET", base+"/v2/go-zpkg/packages/curl.se/manifests/no-such-tag", ctype, nil)
	p.check("missing manifest go-zpkg/packages -> 404 promptly", st == 404 && d < 3*time.Second, fmt.Sprintf("%d in %s", st, d.Round(time.Millisecond)))
}

func (p *prober) verify(host, file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	rc := regclient.New(regclient.WithConfigHost(config.Host{Name: host, TLS: config.TLSDisabled}))
	ctx := context.Background()
	n, bad := 0, 0
	for _, ln := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		f := strings.Split(ln, "\t")
		if len(f) < 3 {
			fmt.Fprintln(p.out, "BAD LINE", ln)
			bad++
			continue
		}
		r, err := ref.New(host + "/" + f[0] + ":" + f[1])
		if err != nil {
			fmt.Fprintln(p.out, "REF", err)
			bad++
			continue
		}
		m, err := rc.ManifestHead(ctx, r)
		n++
		if err != nil || m.GetDescriptor().Digest.String() != f[2] {
			bad++
			fmt.Fprintf(p.out, "MISMATCH %s:%s want %s err=%v\n", f[0], f[1], f[2], err)
		}
	}
	fmt.Fprintf(p.out, "verified %d lines, %d bad\n", n, bad)
	p.failed = p.failed || bad > 0
	return nil
}
