package main

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

var (
	skipOnlyPattern   = regexp.MustCompile(`\b(?:t\.(?:Skip|Skipf|SkipNow)|test\.(?:skip|only)|it\.(?:skip|only)|describe\.(?:skip|only))\s*\(`)
	testDeclPattern   = regexp.MustCompile(`^\s*(?:func\s+Test\w+\s*\(|test\s*\()`)
	assertionPattern  = regexp.MustCompile(`\b(?:t\.(?:Fatal|Fatalf|Error|Errorf)|assert\.\w+|require\.\w+|expect)\s*\(`)
	zeroCommitPattern = regexp.MustCompile(`^0+$`)
)

func runTestGuard(args []string) error {
	base, err := parseTestGuardBase(args)
	if err != nil {
		return err
	}
	if base == "" || zeroCommitPattern.MatchString(base) {
		fmt.Println("test-guard: skipping (no base commit)")
		return nil
	}
	diffRange := base + "...HEAD"
	nameStatus, err := gitOutput("diff", "--name-status", diffRange)
	if err != nil {
		return fmt.Errorf("git diff --name-status %s: %w", diffRange, err)
	}
	patch, err := gitOutput("diff", "--unified=0", "--no-color", diffRange)
	if err != nil {
		return fmt.Errorf("git diff --unified=0 %s: %w", diffRange, err)
	}
	violations := analyzeTestDiff(nameStatus, patch)
	if len(violations) > 0 {
		return fmt.Errorf("test-guard violations against %s:\n- %s", base, strings.Join(violations, "\n- "))
	}
	fmt.Printf("test-guard: ok (base=%s)\n", base)
	return nil
}

func parseTestGuardBase(args []string) (string, error) {
	if len(args) == 2 && args[0] == "--base" && strings.TrimSpace(args[1]) != "" {
		return strings.TrimSpace(args[1]), nil
	}
	if len(args) == 1 && strings.HasPrefix(args[0], "--base=") {
		val := strings.TrimSpace(strings.TrimPrefix(args[0], "--base="))
		if val != "" {
			return val, nil
		}
	}
	return "", errors.New("usage: go run ./tools/check test-guard --base <git-ref>")
}

func gitOutput(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func isTestFile(path string) bool {
	return strings.HasSuffix(path, "_test.go") ||
		strings.HasSuffix(path, ".test.mjs") ||
		strings.HasSuffix(path, ".test.js") ||
		strings.HasSuffix(path, ".test.ts") ||
		strings.HasSuffix(path, ".test.tsx") ||
		strings.HasSuffix(path, ".spec.ts") ||
		strings.HasSuffix(path, ".spec.js")
}

func isProdSourceFile(path string) bool {
	if isTestFile(path) || path == "plugins/dsh-agent-bridge/client.js" {
		return false
	}
	for _, ext := range []string{".go", ".js", ".mjs", ".ts", ".tsx"} {
		if strings.HasSuffix(path, ext) {
			return true
		}
	}
	return false
}

type testFileDelta struct {
	addedDecls      int
	removedDecls    int
	addedAsserts    int
	removedAsserts  int
	addedSkipOrOnly int
}

func analyzeTestDiff(nameStatus, patch string) []string {
	var violations []string
	touchedProd := false

	for _, raw := range strings.Split(nameStatus, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		status := fields[0]
		path := fields[len(fields)-1]
		if status == "D" && isTestFile(fields[1]) {
			violations = append(violations, fmt.Sprintf("deleted-test-file: %s", fields[1]))
			continue
		}
		if isProdSourceFile(path) {
			touchedProd = true
		}
	}

	deltas := make(map[string]*testFileDelta)
	var fileOrder []string
	var curFile string

	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			curFile = ""
		case strings.HasPrefix(line, "+++ b/"):
			candidate := strings.TrimPrefix(line, "+++ b/")
			if isTestFile(candidate) {
				curFile = candidate
				if _, ok := deltas[curFile]; !ok {
					deltas[curFile] = &testFileDelta{}
					fileOrder = append(fileOrder, curFile)
				}
			} else {
				curFile = ""
			}
		case curFile == "" || strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "@@"):
			continue
		case strings.HasPrefix(line, "+"):
			body := line[1:]
			code := stripStringsAndComments(body)
			d := deltas[curFile]
			if skipOnlyPattern.MatchString(code) {
				d.addedSkipOrOnly++
			}
			if testDeclPattern.MatchString(code) {
				d.addedDecls++
			}
			if assertionPattern.MatchString(code) {
				d.addedAsserts++
			}
		case strings.HasPrefix(line, "-"):
			body := line[1:]
			code := stripStringsAndComments(body)
			d := deltas[curFile]
			if testDeclPattern.MatchString(code) {
				d.removedDecls++
			}
			if assertionPattern.MatchString(code) {
				d.removedAsserts++
			}
		}
	}

	for _, f := range fileOrder {
		d := deltas[f]
		if d.addedSkipOrOnly > 0 {
			violations = append(violations, fmt.Sprintf("new-skip-or-only: %s (%d)", f, d.addedSkipOrOnly))
		}
		if d.removedDecls > d.addedDecls {
			violations = append(violations, fmt.Sprintf("dropped-test-case: %s (-%d/+%d)", f, d.removedDecls, d.addedDecls))
		}
		if d.removedAsserts > d.addedAsserts {
			violations = append(violations, fmt.Sprintf("weakened-assertions: %s (-%d/+%d)", f, d.removedAsserts, d.addedAsserts))
		}
		if touchedProd && d.removedAsserts > 0 {
			violations = append(violations, fmt.Sprintf("source-and-assertion: %s removed %d assertion line(s) alongside source edits", f, d.removedAsserts))
		}
	}

	return violations
}

func stripStringsAndComments(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' && quote != '`' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '/' && i+1 < len(line) && line[i+1] == '/' {
			break
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}
