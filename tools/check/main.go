// Command check runs the project's daily verification checks from the module root.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	linterModule = "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0"
	vulnModule   = "golang.org/x/vuln/cmd/govulncheck@v1.9.0"
)

func main() {
	if err := check(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func execCmd(name string, args ...string) error {
	fmt.Printf("+ %s %s\n", name, strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func resolveTool(envVar, module string, args ...string) (string, []string) {
	if path := strings.TrimSpace(os.Getenv(envVar)); path != "" {
		return path, args
	}
	return "go", append([]string{"run", module}, args...)
}

func runTool(envVar, module string, args ...string) error {
	name, cmdArgs := resolveTool(envVar, module, args...)
	return execCmd(name, cmdArgs...)
}

func check(args []string) error {
	mode, err := checkMode(args)
	if err != nil {
		return err
	}
	if err := os.Setenv("GOWORK", "off"); err != nil {
		return err
	}
	if _, err := os.Stat("go.mod"); err != nil {
		return fmt.Errorf("run from the module root: %w", err)
	}
	switch mode {
	case "fmt":
		return formatFiles()
	case "vuln":
		return runTool("GOVULNCHECK_BIN", vulnModule, "./...")
	}
	if err := checkFormat(); err != nil {
		return err
	}
	if err := execCmd("go", "vet", "./..."); err != nil {
		return err
	}
	if err := runTool("GOLANGCI_LINT_BIN", linterModule, "run"); err != nil {
		return err
	}
	return execCmd("go", "test", "-race", "-count=1", "./...")
}

func checkMode(args []string) (string, error) {
	if len(args) == 0 {
		return "check", nil
	}
	if len(args) == 1 && (args[0] == "fmt" || args[0] == "vuln") {
		return args[0], nil
	}
	return "", errors.New("usage: go run ./tools/check [fmt|vuln]")
}

func goFiles() ([]string, error) {
	var paths []string
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			name := entry.Name()
			if path != "." && (strings.HasPrefix(name, ".") || name == "artifacts" || name == "vendor" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), ".go") {
			paths = append(paths, path)
		}
		return nil
	})
	return paths, err
}

func formatFiles() error {
	paths, err := goFiles()
	if err != nil || len(paths) == 0 {
		return err
	}
	return execCmd("gofmt", append([]string{"-w"}, paths...)...)
}

func checkFormat() error {
	paths, err := goFiles()
	if err != nil || len(paths) == 0 {
		return err
	}
	cmd := exec.Command("gofmt", append([]string{"-l"}, paths...)...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	if files := strings.TrimSpace(string(out)); files != "" {
		return fmt.Errorf("unformatted Go files (run 'go run ./tools/check fmt'):\n%s", files)
	}
	return nil
}
