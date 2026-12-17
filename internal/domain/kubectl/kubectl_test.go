package kubectl

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitReadsTheQuotingPeopleType(t *testing.T) {
	for line, want := range map[string][]string{
		`get pods -l app=api`:                              {"get", "pods", "-l", "app=api"},
		`get pods -o jsonpath='{.items[*].metadata.name}'`: {"get", "pods", "-o", "jsonpath={.items[*].metadata.name}"},
		`annotate pod api note="two words"`:                {"annotate", "pod", "api", "note=two words"},
		`  get   pods  `:                                   {"get", "pods"},
		`get pod a\ b`:                                     {"get", "pod", "a b"},
		`label pod api x=''`:                               {"label", "pod", "api", "x="},
	} {
		got, err := Split(line)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Split(%q) = %q, %v; want %q", line, got, err, want)
		}
	}
	if _, err := Split(`get pods -l 'app=api`); err == nil {
		t.Error("an unclosed quote must be reported, not run")
	}
}

func TestSplitPartialSeparatesTheWordBeingTyped(t *testing.T) {
	for line, want := range map[string]struct {
		args    []string
		partial string
	}{
		"":             {nil, ""},
		"ge":           {[]string{}, "ge"},
		"get ":         {[]string{"get"}, ""},
		"get po":       {[]string{"get"}, "po"},
		"get pods -n ": {[]string{"get", "pods", "-n"}, ""},
	} {
		args, partial := SplitPartial(line)
		if len(args) != len(want.args) || partial != want.partial {
			t.Errorf("SplitPartial(%q) = %q, %q; want %q, %q", line, args, partial, want.args, want.partial)
		}
	}
}

func TestQuoteSurvivesARoundTrip(t *testing.T) {
	args := []string{"get", "pods", "-o", "jsonpath={.items[*].metadata.name}", "it's", ""}
	back, err := Split(Quote(args))
	if err != nil || !reflect.DeepEqual(back, args) {
		t.Errorf("%q came back as %q (%v)", args, back, err)
	}
}

func TestClassify(t *testing.T) {
	for line, want := range map[string]Class{
		"get pods":                          Reads,
		"-n kube-system get pods":           Reads,
		"describe deployment api":           Reads,
		"logs api-0 --tail 50":              Reads,
		"rollout status deployment/api":     Reads,
		"rollout history deployment/api":    Reads,
		"auth can-i delete pods":            Reads,
		"top pods":                          Reads,
		"rollout restart deployment/api":    Changes,
		"rollout undo deployment/api":       Changes,
		"delete pod api-0":                  Changes,
		"apply -f x.yaml":                   Changes,
		"scale deployment api --replicas 0": Changes,
		"auth reconcile -f rbac.yaml":       Changes,
		"neat get pod api-0":                Changes, // a plugin: unknown, so it asks
		"exec api-0 -- ls /":                Session,
		"cp api-0:/tmp/x ./x":               Session,
		"exec -it api-0 -- sh":              Interactive,
		"exec api-0 -ti -- sh":              Interactive,
		"port-forward svc/api 8080:80":      Interactive,
		"logs -f api-0":                     Interactive,
		"get pods -w":                       Interactive,
		"edit deployment api":               Interactive,
		"completion bash":                   Local,
		"config use-context prod":           Refused,
		"config view --raw":                 Refused,
		"get pods --context prod":           Refused,
		"--context=prod get pods":           Refused,
		"get pods --kubeconfig /tmp/other":  Refused,
		"get pods --as system:admin":        Refused,
		"":                                  Refused,
		"-n payments":                       Refused,
	} {
		args, _ := Split(line)
		if got := Classify(args); got.Class != want {
			t.Errorf("Classify(%q) = %v (%s), want %v", line, got.Class, got.Reason, want)
		}
	}
}

func TestACommandInsideAContainerDoesNotDecideTheClass(t *testing.T) {
	// "--context" after the bare "--" is an argument of the container's
	// command, and "-f" there is not kubectl's --follow.
	args, _ := Split("exec api-0 -- curl --context x -f http://localhost")
	if got := Classify(args); got.Class != Session {
		t.Errorf("got %v (%s)", got.Class, got.Reason)
	}
}

func TestEveryRefusalSaysWhatToDoInstead(t *testing.T) {
	for _, line := range []string{"config view", "get pods --context x", "edit deploy api", "logs -f api", "port-forward x 1:1", ""} {
		args, _ := Split(line)
		if v := Classify(args); len(v.Reason) < 20 {
			t.Errorf("%q: a refusal needs a reason, got %q", line, v.Reason)
		}
	}
}

func TestScopedUsesTheSessionsNamespaceUnlessTheCommandNamesOne(t *testing.T) {
	session := Scope{Context: "dev", Namespace: "payments"}
	for line, want := range map[string]string{
		"get pods":                "get pods -n payments",
		"get pods -n kube-system": "get pods -n kube-system",
		"get pods -A":             "get pods -A",
		"get pods --namespace=x":  "get pods --namespace=x",
		"exec api-0 -- ls -n":     "exec api-0 -n payments -- ls -n",
		"completion bash":         "completion bash",
	} {
		args, _ := Split(line)
		if got := strings.Join(Scoped(args, session), " "); got != want {
			t.Errorf("Scoped(%q) = %q, want %q", line, got, want)
		}
	}
	args, _ := Split("get pods")
	if got := strings.Join(Scoped(args, Scope{Context: "dev", Namespace: "payments", AllNamespaces: true}), " "); got != "get pods -A" {
		t.Errorf("a session on all namespaces lists all of them, got %q", got)
	}
}

func TestLineAlwaysNamesTheContextFirst(t *testing.T) {
	got := Line(Scope{Context: "admin@prod eu"}, Get("deployments.apps", "api", "payments"))
	if got != `kubectl --context 'admin@prod eu' get deployments.apps api -n payments -o yaml` {
		t.Errorf("got %q", got)
	}
}

func TestLogsCarriesTheSwitchesOfTheLogView(t *testing.T) {
	got := strings.Join(Logs("payments", "api-0", "app", LogOptions{Follow: true, Previous: true, Timestamps: true}), " ")
	if got != "logs api-0 -n payments -c app --previous --timestamps -f" {
		t.Errorf("got %q", got)
	}
}

func TestListFollowsTheScope(t *testing.T) {
	if got := strings.Join(List("pods", Scope{Namespace: "x"}, true), " "); got != "get pods -n x" {
		t.Errorf("got %q", got)
	}
	if got := strings.Join(List("nodes", Scope{Namespace: "x"}, false), " "); got != "get nodes" {
		t.Errorf("a cluster-scoped kind takes no namespace, got %q", got)
	}
}
