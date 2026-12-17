package helm

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

const fixtureRaw = "selected"

func fixtureConfig() clientcmdapi.Config {
	return clientcmdapi.Config{
		Contexts:       map[string]*clientcmdapi.Context{fixtureRaw: {Cluster: fixtureRaw, AuthInfo: "user"}, "other": {Cluster: "other"}},
		Clusters:       map[string]*clientcmdapi.Cluster{fixtureRaw: {Server: "https://selected.invalid"}, "other": {Server: "https://other.invalid"}},
		AuthInfos:      map[string]*clientcmdapi.AuthInfo{"user": {}},
		CurrentContext: "other",
	}
}

// fakeHelm puts a helm on PATH that prints its arguments, then the kubeconfig
// it was pointed at, and fails when a credential override leaked through.
func fakeHelm(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
printf '%s\n' "$@"
if [ -n "$HELM_KUBETOKEN" ]; then exit 8; fi
printf 'KUBECONFIG=%s\n' "$KUBECONFIG"
`
	if err := os.WriteFile(filepath.Join(dir, "helm"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("HELM_KUBETOKEN", "unexpected-override")
	t.Setenv("KUBECONFIG", "/inherited/and/ignored")
}

func TestRunNamesTheSessionsKubeconfigAndCopiesNoCredentials(t *testing.T) {
	fakeHelm(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	raw := fixtureConfig()
	before, _ := json.Marshal(raw)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	output, err := Run(ctx, raw, []string{"/home/me/.kube/config", "/home/me/.kube/work"}, fixtureRaw, "team", []string{"status", "api", "--output", "json"})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	want := []string{"--kube-context", fixtureRaw, "--namespace", "team", "status", "api", "--output", "json",
		"KUBECONFIG=/home/me/.kube/config" + string(os.PathListSeparator) + "/home/me/.kube/work"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("helm was started with %v, want %v", lines, want)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Fatalf("nothing may be written to the temp directory, found %d entries", len(left))
	}
	after, _ := json.Marshal(raw)
	if !bytes.Equal(before, after) {
		t.Fatal("mutated the original kubeconfig")
	}
}

func TestAConfigurationWithoutAFileGetsAPrivateOneThatIsRemoved(t *testing.T) {
	fakeHelm(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	output, err := Run(ctx, fixtureConfig(), nil, fixtureRaw, "team", []string{"list"})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	path := strings.TrimPrefix(lines[len(lines)-1], "KUBECONFIG=")
	if !strings.HasPrefix(path, tmp) {
		t.Fatalf("expected a private file under %s, got %q", tmp, path)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("temporary credentials were not removed")
	}
}

func TestOutputIsBounded(t *testing.T) {
	var b boundedBuffer
	if _, err := b.Write(make([]byte, maxOutput+1)); err == nil {
		t.Fatal("accepted oversized output")
	}
}
