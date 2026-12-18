// Package installer checks the installer scripts themselves, not the program they install.
//
// Two Windows installs failed on the same class of defect: a config file written in a form
// the program could not read (a UTF-8 byte-order mark, a single value where an array was
// needed), and a script that reported success without ever reading back what it wrote. This
// test makes that class of defect fail the build instead of an install:
//
//   - a new place that writes a config, service, firewall rule or path must also read it back
//   - JSON is written through one BOM-free writer, never through Set-Content
//   - ConvertTo-Json always states a depth (the default of 2 silently flattens nested objects)
//   - disk_globs is always a JSON array
//
// It scans every script in packaging/ and container/ by walking the tree, so a new script is
// covered the moment it is added; there is no list to keep in step.
package installer

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type rule struct {
	id  string
	why string
	bad *regexp.Regexp
	// unless exempts a line that matches bad (RE2 has no lookahead).
	unless *regexp.Regexp
	// needs: if the file contains a match for `trigger`, it must also contain `needs`.
	trigger *regexp.Regexp
	needs   *regexp.Regexp
	// allow lists files that legitimately break the rule, keyed by base name, with a reason.
	allow map[string]string
}

var rules = []rule{
	{
		id:      "I1",
		why:     "writes a config and never reads it back: a config that does not load is then discovered by a service that will not start",
		trigger: regexp.MustCompile(`Write-HexArchJson|ConvertTo-Json|cat > *"?[^\n"]*config\.json|tee [^\n]*config\.json`),
		needs:   regexp.MustCompile(`Assert-HexArchConfig|config-check|hx_check_config|install-check|install-check`),
	},
	{
		id:     "I2",
		why:    "ConvertTo-Json without -Depth: the default depth of 2 silently flattens nested objects into strings",
		bad:    regexp.MustCompile(`ConvertTo-Json`),
		unless: regexp.MustCompile(`-Depth`),
		allow:  map[string]string{
			// the lint's own negative sample lives in this test file, not in a script
		},
	},
	{
		id:  "I3",
		why: "JSON written with Set-Content/Out-File: PowerShell 5.1 writes a byte-order mark or ANSI, and the program refuses the file. Use Write-HexArchJson (UTF-8, no BOM, atomic)",
		bad: regexp.MustCompile(`(Set-Content|Out-File|Add-Content)[^\n]*\.json`),
	},
	{
		id:  "I4",
		why: "-Encoding UTF8 writes a UTF-8 byte-order mark on PowerShell 5.1; use [IO.File]::WriteAllText with UTF8Encoding($false)",
		bad: regexp.MustCompile(`-Encoding +UTF8(\s|$|")`),
	},
	{
		id:      "I5",
		why:     "registers a service and never reads the registration back",
		trigger: regexp.MustCompile(`New-Service`),
		needs:   regexp.MustCompile(`sc\.exe qc|Get-Service`),
	},
	{
		id:      "I6",
		why:     "opens a firewall port and never reads the rule back, so an existing rule with another port is reported as opened",
		trigger: regexp.MustCompile(`New-NetFirewallRule`),
		needs:   regexp.MustCompile(`Get-NetFirewallRule`),
	},
	{
		id:  "I7",
		why: `disk_globs written as a JSON string instead of an array: the program cannot unmarshal it ("cannot unmarshal string into Go struct field Config.disk_globs")`,
		bad: regexp.MustCompile(`"disk_globs" *: *"`),
	},
	{
		id:      "I8",
		why:     "writes a systemd unit or a compose file and never checks the service came up",
		trigger: regexp.MustCompile(`systemctl enable --now|docker compose .* up -d`),
		needs:   regexp.MustCompile(`systemctl is-active|install-check|curl -k|pg_isready|config-check|healthy`),
	},
}

// scripts returns every installer script in the tree, so a new one is covered automatically.
func scripts(t *testing.T) []string {
	t.Helper()
	root := filepath.Join("..", "..")
	var out []string
	for _, dir := range []string{"packaging", "container"} {
		err := filepath.Walk(filepath.Join(root, dir), func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			switch strings.ToLower(filepath.Ext(p)) {
			case ".sh", ".ps1":
				out = append(out, p)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if len(out) < 8 {
		t.Fatalf("found only %d installer scripts: the walk is broken, so this test would pass on anything", len(out))
	}
	return out
}

// isComment keeps the rules off documentation and commented-out lines.
func isComment(line string) bool {
	s := strings.TrimSpace(line)
	return strings.HasPrefix(s, "#") || strings.HasPrefix(s, "//") || strings.HasPrefix(s, "<#") || strings.HasPrefix(s, "::")
}

func scan(t *testing.T, path, body string) []string {
	t.Helper()
	var bad []string
	base := filepath.Base(path)
	for _, r := range rules {
		if reason, ok := r.allow[base]; ok {
			_ = reason
			continue
		}
		if r.trigger != nil {
			if !r.trigger.MatchString(body) {
				continue
			}
			if r.needs.MatchString(body) {
				continue
			}
			bad = append(bad, path+": "+r.id+": "+r.why)
			continue
		}
		for i, line := range strings.Split(body, "\n") {
			if isComment(line) {
				continue
			}
			if r.bad.MatchString(line) && (r.unless == nil || !r.unless.MatchString(line)) {
				bad = append(bad, path+":"+strconv.Itoa(i+1)+": "+r.id+": "+r.why+" | "+strings.TrimSpace(line))
			}
		}
	}
	return bad
}

func TestInstallerScriptsWriteAndReadBack(t *testing.T) {
	var problems []string
	for _, p := range scripts(t) {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		problems = append(problems, scan(t, p, string(b))...)
	}
	for _, p := range problems {
		t.Errorf("%s", p)
	}
}

// TestRulesCatchAKnownBadWrite proves the rules still match something: a lint that quietly
// stops matching would let the whole class of defect back in while this test stayed green.
func TestRulesCatchAKnownBadWrite(t *testing.T) {
	samples := []string{
		`$j | ConvertTo-Json | Set-Content $conf`,
		`$j | ConvertTo-Json -Depth 8 | Set-Content 'C:\ProgramData\HexArch\config.json'`,
		`Set-Content -Encoding UTF8 $cfgPath $json`,
		`{ "disk_globs": "D:\ARCH*" }`,
		`$cfg | ConvertTo-Json`,
	}
	want := map[string]string{
		samples[0]: "I2", // no depth, and Set-Content on JSON (I3 too)
		samples[1]: "I3", // Set-Content on a .json path
		samples[2]: "I4",
		samples[3]: "I7",
		samples[4]: "I2",
	}
	for _, s := range samples {
		got := scan(t, "sample.ps1", s)
		found := false
		for _, g := range got {
			if strings.Contains(g, want[s]) {
				found = true
			}
		}
		if !found {
			t.Errorf("rule %s did not catch %q; got %v", want[s], s, got)
		}
	}
	// and the write-without-read-back rule
	if got := scan(t, "sample.sh", "cat > \"$D/config.json\" <<EOF\n{}\nEOF\n"); len(got) == 0 {
		t.Errorf("I1 did not catch a config write with no read-back")
	}
	if got := scan(t, "sample.sh", "cat > \"$D/config.json\" <<EOF\n{}\nEOF\nhx_check_config \"$D/config.json\" \"$HX\"\n"); len(got) != 0 {
		t.Errorf("I1 flagged a config write that is read back: %v", got)
	}
}
