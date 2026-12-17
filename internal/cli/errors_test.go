package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAConfigTypoIsAConfigProblemNotAKubeconfigOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("thme: dark\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	results := runDoctor(t.Context(), globalFlags{configPath: path, kubeconfig: "../ui/app/testdata/kubeconfig.yaml"})
	if len(results) != 1 || results[0].name != stageConfig {
		t.Fatalf("want one failed config check, got %+v", results)
	}
	if !strings.Contains(results[0].detail, `did you mean "theme"?`) || !strings.Contains(results[0].hint, path) {
		t.Errorf("the check must name the option and the file: %+v", results[0])
	}
}

func TestAMissingKubeconfigSaysWhereOneComesFrom(t *testing.T) {
	_, err := prepare(globalFlags{configPath: filepath.Join(t.TempDir(), "none.yaml"), kubeconfig: filepath.Join(t.TempDir(), "absent")})
	var failed *startupError
	if !errors.As(err, &failed) || failed.stage != stageKubeconfig || !strings.Contains(failed.hint, "--kubeconfig") {
		t.Fatalf("got %v", err)
	}
}

func TestARefusedReadPointsAtSecuritySoftware(t *testing.T) {
	for _, err := range []error{
		fmt.Errorf("read config: %w", fs.ErrPermission),
		// client-go reports a kubeconfig it could not open as text only.
		errors.New(`error loading config file "/home/me/.kube/config": open /home/me/.kube/config: permission denied`),
		errors.New(`open /Users/me/.kube/config: operation not permitted`),
		errors.New(`open C:\Users\me\.kube\config: Access is denied`),
	} {
		var failed *startupError
		if !errors.As(kubeconfigError(err), &failed) || !strings.Contains(failed.hint, "security software") {
			t.Errorf("%v: hint %q", err, failed.hint)
		}
	}
	var failed *startupError
	if errors.As(kubeconfigError(errors.New("stat /x: no such file or directory")), &failed); strings.Contains(failed.hint, "security software") {
		t.Error("a missing file is not a refused one")
	}
}

func TestAWrongCommandLinePointsAtTheHelp(t *testing.T) {
	if usageHint(errors.New(`unknown command "foo" for "correlux"`)) == "" || usageHint(errors.New("connection refused")) != "" {
		t.Error("only a mistake on the command line gets the usage hint")
	}
}
