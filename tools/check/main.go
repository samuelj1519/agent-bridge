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
	if len(args) > 0 && args[0] == "test-guard" {
		if _, err := os.Stat("go.mod"); err != nil {
			return fmt.Errorf("run from the module root: %w", err)
		}
		return runTestGuard(args[1:])
	}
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
	case "full":
		if err := runQuickChecks(true); err != nil {
			return err
		}
		return runTool("GOVULNCHECK_BIN", vulnModule, "./...")
	}
	return runQuickChecks(false)
}

func runQuickChecks(requirePluginDevDeps bool) error {
	if err := checkFormat(); err != nil {
		return err
	}
	if err := execCmd("go", "vet", "./..."); err != nil {
		return err
	}
	if err := runTool("GOLANGCI_LINT_BIN", linterModule, "run"); err != nil {
		return err
	}
	if err := execCmd("go", "test", "-race", "-count=1", "./..."); err != nil {
		return err
	}
	return checkDSHPlugin(requirePluginDevDeps)
}

func checkDSHPlugin(requireDevDeps bool) error {
	pluginDir := filepath.Join("plugins", "dsh-agent-bridge")
	if _, err := os.Stat(filepath.Join(pluginDir, "index.test.mjs")); err != nil {
		return nil
	}
	if _, err := exec.LookPath("node"); err != nil {
		if requireDevDeps {
			return fmt.Errorf("node is required for full checks: %w", err)
		}
		return nil
	}
	if err := execCmd("node", "--test", filepath.Join(pluginDir, "index.test.mjs")); err != nil {
		return err
	}
	nodeModules := filepath.Join(pluginDir, "node_modules")
	if _, err := os.Stat(nodeModules); err != nil {
		if !requireDevDeps {
			return nil
		}
		if err := execCmd("npm", "--prefix", pluginDir, "ci", "--prefer-offline", "--no-audit", "--no-fund"); err != nil {
			return fmt.Errorf("install plugin devDependencies in %s: %w", pluginDir, err)
		}
	}
	if err := execCmd("npm", "--prefix", pluginDir, "run", "typecheck"); err != nil {
		return err
	}
	return execCmd("npm", "--prefix", pluginDir, "run", "check:build")
}

func checkMode(args []string) (string, error) {
	if len(args) == 0 {
		return "check", nil
	}
	if len(args) == 1 && (args[0] == "fmt" || args[0] == "vuln" || args[0] == "full") {
		return args[0], nil
	}
	return "", errors.New("usage: go run ./tools/check [fmt|vuln|full]")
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
