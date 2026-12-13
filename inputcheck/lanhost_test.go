package main

import (
	"strings"
	"testing"
)

// The same machine under another name must meet the same gate (#554): IPv6 in
// brackets, a trailing dot, a leading-zero octet (decimal or octal reading) and
// a doubled scheme are refused under LAN-NAMESPACE-DENIED for oci_to and
// seed_dist alike.
func TestMoreSpellingsOfALANRegistryAreJudged(t *testing.T) {
	for _, dest := range []string{
		"oci://http://[::ffff:157.136.251.172]:5111/seed-a",
		"oci://[::ffff:9d88:fbac]:5111/seed-a",
		"oci://[::ffff:10.46.81.1]:5111/seed-a",
		"oci://[::ffff:10.46.81.1]/seed-a",
		"oci://http://157.136.251.172.:5111/seed-a",
		"oci://http://157.136.251.172..:5111/seed-a",
		"oci://http://10.46.81.1.:5111/x",
		"oci://http://0157.136.251.172:5111/seed-a",
		"oci://http://157.136.251.0172:5111/seed-a",
		"oci://http://010.46.81.1:5111/seed-a",
		"oci://http://012.056.0121.01:5111/seed-a",
		// inet_aton reads each octet by its own prefix (glibc inet_aton(3)).
		"oci://http://0235.136.251.172:5111/seed-a",
		"oci://http://012.46.81.1:5111/seed-a",
		"oci://http://0x9d.136.251.172:5111/seed-a",
		"oci://http://0xa.46.81.1:5111/seed-a",
		"oci://http://157.0x88.251.0254:5111/seed-a",
		"oci://http://157.136.64428:5111/seed-a",
		"oci://http://157.8977324:5111/seed-a",
		"oci://http://0x9d88fbac:5111/seed-a",
		"oci://http://2643000236:5111/seed-a",
		"oci://http://10.46.81.1.:5111/seed-a",
		// IPv4-compatible IPv6.
		"oci://http://[::157.136.251.172]:5111/seed-a",
		"oci://[::10.46.81.1]:5111/seed-a",
		"oci://[::9d88:fbac]:5111/seed-a",
		"oci://http://http://157.136.251.172:5111/seed-a",
		"oci://http://https://10.46.81.1:5111/seed-a",
		"oci://https://HTTP://157.136.251.172:5111/seed-a",
		"oci://http://http://127.0.0.1:5111/seed-a",
		"oci://oci://ghcr.io/x",
		"oci://[::1/seed-a",
		"oci://[nothex]:5111/seed-a",
		"oci://[::1]x/seed-a",
	} {
		for _, field := range []string{"oci_to", "seed_dist"} {
			err := checkLANNamespace(field, dest)
			if err == nil || codeOf(err) != codeLANNamespaceDenied {
				t.Errorf("%s %s: err = %v, want %s", field, dest, err, codeLANNamespaceDenied)
			}
		}
	}
	in := ok()
	in.Flags["test_only"] = ""
	in.SeedDist = "oci://[::ffff:157.136.251.172]:5111/seed-a"
	if _, err := Validate(in); err == nil || codeOf(err) != codeLANNamespaceDenied {
		t.Errorf("Validate seed_dist: err = %v, want %s", err, codeLANNamespaceDenied)
	}
}

// What is not a LAN registry stays unjudged: another host, another port, the
// IPv6 loopback, a zero-padded quad that is no LAN host in either reading, and
// text that is not a dotted quad.
// A part that is not a number reads as nothing, not as zero: with a table host
// that holds a zero octet, `10.zz.0.1` must not read as it while `10.00.0.1`,
// which does read as it, is ambiguous.
func TestAPartThatIsNotANumberReadsAsNoHost(t *testing.T) {
	saved := lanRegistries
	t.Cleanup(func() { lanRegistries = saved })
	lanRegistries = []struct{ arch, hostPort string }{{"x", "10.0.0.1:5111"}}
	if !ambiguousLAN("10.00.0.1") {
		t.Error("10.00.0.1 reads as the table host and is not ambiguous")
	}
	if ambiguousLAN("10.zz.0.1") {
		t.Error("10.zz.0.1 does not read as any host and is judged ambiguous")
	}
}

func TestSpellingsOfOtherHostsAreNotJudgedAsLAN(t *testing.T) {
	for _, dest := range []string{
		"oci://[::1]:5111/x",
		"oci://http://[::ffff:127.0.0.1]:5000/x",
		"oci://http://[::ffff:157.136.251.172]:5112/x",
		"oci://http://010.0.0.1:5111/x",
		"oci://http://09.46.81.1:5111/x",
		"oci://http://0x7f.0.0.1:5000/x",
		"oci://http://1.2.3:5111/x",
		"oci://http://1.2.3.4.5:5111/x",
		"oci://http://0xzz.1.1.1:5111/x",
		"oci://http://0x.1.1.1:5111/x",
		"oci://http://256.1.1.1:5111/x",
		"oci://http://1.2.99999:5111/x",
		"oci://http://1.256.3.4:5111/x",
		// inet_aton refuses a fifth part and a last part wider than its room,
		// which would otherwise carry into the previous byte.
		"oci://http://157.136.251.172.0:5111/x",
		"oci://http://157.136.250.428:5111/x",
		"oci://http://156.25754540:5111/x",
		"oci://http://[::127.0.0.1]:5000/x",
		"oci://http://[2001:db8::157.136.251.172]:5111/x",
		"oci://http://1.2.3.4:5111/x",
		"oci://http://a.b.c.d:5111/x",
		"oci://http://1.2.3.4.5:5111/x",
		"oci://http://300.1.1.1:5111/x",
		"oci://http://157.136.251.172x:5111/x",
		"oci://ghcr.io/x://y",
	} {
		if err := checkLANNamespace("oci_to", dest); err != nil {
			t.Errorf("%s: %v", dest, err)
		}
	}
}

func TestRedactDropsTheUserinfoAndNothingElse(t *testing.T) {
	for in, want := range map[string]string{
		"oci://http://u:s3cret@h:5111/x":         "oci://http://REDACTED@h:5111/x",
		"oci://http://http://u:s3cret@h/x":       "oci://http://http://REDACTED@h/x",
		"oci://u:s3cret@h":                       "oci://REDACTED@h",
		"u:s3cret@h/x":                           "REDACTED@h/x",
		"oci://http://a@b@h/x@sha256:" + hex64:   "oci://http://REDACTED@h/x@sha256:" + hex64,
		"oci://ghcr.io/x@sha256:" + hex64:        "oci://ghcr.io/x@sha256:" + hex64,
		"u:t@registry:5000":                      "REDACTED@registry:5000",
		"u:t@ghcr.io:443":                        "REDACTED@ghcr.io:443",
		"oci://u:t@registry:5000":                "oci://REDACTED@registry:5000",
		"oci://u:t@registry":                     "oci://REDACTED@registry",
		"oci://u:t@sha256:" + hex64:              "oci://REDACTED@sha256:" + hex64,
		"oci://http://157.136.251.172:5111/seed": "oci://http://157.136.251.172:5111/seed",
		"":                                       "",
		"oci://http://u:pa/ss@h:5111/x":          "oci://http://REDACTED@h:5111/x",
		"oci://u:p/a/s@h/x@sha256:" + hex64:      "oci://REDACTED@h/x@sha256:" + hex64,
	} {
		if got := redact(in); got != want {
			t.Errorf("redact(%q) = %q, want %q", in, got, want)
		}
	}
}

// No refusal, and no line the command prints, may echo a secret typed into a
// destination. Every dispatch below carries `u:s3cret@`; each is refused (but
// the last, a valid one whose confirmation line names the destination).
func TestNoRefusalEchoesTheUserinfoOfADestination(t *testing.T) {
	const secret = "s3cret"
	key := "lan-1-1:RWQf6LRCGA9i53mlYecO4IzT51TGPpvWucNSCh1CBM0QTaLn73Y7GFO3"
	with := func(f func(*Inputs)) Inputs {
		in := okTo("oci://127.0.0.1:5000/out")
		f(&in)
		return in
	}
	cases := map[string]Inputs{
		"oci_to not oci":          okTo("http://u:s3cret@h/x"),
		"oci_to bad chars":        okTo("oci://u:s3cret@h/x y"),
		"oci_to no repository":    okTo("oci://u:s3cret@h"),
		"dist_from not oci":       with(func(i *Inputs) { i.DistFrom = "http://u:s3cret@h/x" }),
		"dist_from bad chars":     with(func(i *Inputs) { i.DistFrom = "oci://u:s3cret@h/x y" }),
		"dist_from no repository": with(func(i *Inputs) { i.DistFrom = "oci://u:s3cret@h" }),
		"dist_from go-pkgx":       with(func(i *Inputs) { i.DistFrom = "oci://u:s3cret@go-pkgx.io/x" }),
		"seed_dist not oci":       with(func(i *Inputs) { i.SeedDist = "http://u:s3cret@h/x" }),
		"seed_dist bad chars":     with(func(i *Inputs) { i.SeedDist = "oci://u:s3cret@h/x y" }),
		"seed_dist no repository": with(func(i *Inputs) { i.SeedDist = "oci://u:s3cret@h" }),
		"effective go-pkgx":       okTo("oci://u:s3cret@go-pkgx.io/x"),
		"effective look-alike":    okTo("oci://u:s3cret@go-zpkg.io/x"),
		"extra keys hosted": with(func(i *Inputs) {
			i.OCITo, i.ExtraKeys = "oci://u:s3cret@ghcr.io/x", key
		}),
		"seed pass hosted": with(func(i *Inputs) {
			i.OCITo = "oci://u:s3cret@ghcr.io/x"
			i.Flags["bootstrap"] = "seed"
		}),
		"second pass hosted source": with(func(i *Inputs) {
			i.DistFrom, i.ExtraKeys, i.Pass1Ledger = "oci://u:s3cret@ghcr.io/x", key, testLedger
		}),
		"second pass no port": with(func(i *Inputs) {
			i.DistFrom, i.ExtraKeys, i.Pass1Ledger = "oci://u:s3cret@127.0.0.1/x", key, testLedger
		}),
		"runner github LAN": with(func(i *Inputs) {
			i.OCITo, i.Runner = "oci://http://157.136.251.172:5111/seed-a", "github"
		}),
		"no path with port":    okTo("oci://u:s3cret@registry:5000"),
		"no path without port": okTo("oci://u:s3cret@ghcr.io"),
		"no path with scheme":  okTo("oci://http://u:s3cret@registry:5000"),
		"LAN userinfo":         okTo("oci://http://u:s3cret@157.136.251.172:5111/seed-a"),
		"LAN lowercase":        okTo("oci://HTTP://157.136.251.172:5111/seed-a"),
		"LAN mapped v6":        okTo("oci://[::ffff:157.136.251.172]:5111/seed-a"),
	}
	for name, in := range cases {
		_, err := Validate(in)
		if err == nil {
			if name != "runner github LAN" && name != "second pass no port" {
				t.Errorf("%s: accepted", name)
			}
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the refusal echoes the credential: %v", name, err)
		}
	}
	for _, args := range [][]string{
		{"--lane", "oci://u:s3cret@h/x y"},
		{"--lane", "oci://u:s3cret@h/x"},
	} {
		out, errOut, _ := runCmd(args...)
		if strings.Contains(out+errOut, secret) {
			t.Errorf("%v: the output echoes the credential: %q %q", args, out, errOut)
		}
	}
	setEnv(t, map[string]string{"IN_OCI_TO": "oci://u:s3cret@127.0.0.1:5000/out"})
	out, errOut, code := runCmd("--check-only")
	if strings.Contains(out+errOut, secret) {
		t.Errorf("exit %d: the output echoes the credential: %q %q", code, out, errOut)
	}
	if !strings.Contains(out+errOut, "REDACTED@") {
		t.Errorf("exit %d: the destination is not named at all: %q %q", code, out, errOut)
	}
}
