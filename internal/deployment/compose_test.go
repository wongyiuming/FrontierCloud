package deployment

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNativeCompilationBudgetDoesNotChangeRuntimeEnvironment(t *testing.T) {
	root, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	alias, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile.gin"))
	if err != nil || strings.ReplaceAll(string(root), "\r\n", "\n") != strings.ReplaceAll(string(alias), "\r\n", "\n") {
		t.Fatal("native root and explicit alias diverged", err)
	}
	for _, file := range []string{"Dockerfile", "Dockerfile.gin"} {
		contents, err := os.ReadFile(filepath.Join("..", "..", file))
		if err != nil {
			t.Fatal(err)
		}
		text := string(contents)
		if !strings.Contains(text, "GOMEMLIMIT=600MiB GOGC=25 GOMAXPROCS=2") || strings.Contains(text, "ENV GOMEMLIMIT") {
			t.Fatal("compiler GC budget missing or leaked into runtime", file)
		}
		if !strings.Contains(text, "GOMAXPROCS=2 CGO_ENABLED=0 /usr/local/go/bin/go build -p=1") || strings.Contains(text, "ENV GOMAXPROCS") {
			t.Fatal("compile budget missing or incorrectly applied to runtime", file)
		}
		if file == "Dockerfile" && !strings.Contains(text, "GOMAXPROCS=2 CGO_ENABLED=0 /usr/local/go/bin/go test -p=1 ./...") {
			t.Fatal("native image unit compilation is unbounded")
		}
	}
}

type composeService struct {
	Image       string            `json:"image"`
	Command     []string          `json:"command"`
	User        string            `json:"user"`
	MemoryLimit json.Number       `json:"mem_limit"`
	CapAdd      []string          `json:"cap_add"`
	CapDrop     []string          `json:"cap_drop"`
	Environment map[string]string `json:"environment"`
	Build       struct {
		Dockerfile string            `json:"dockerfile"`
		Args       map[string]string `json:"args"`
	} `json:"build"`
	DependsOn map[string]struct {
		Condition string `json:"condition"`
	} `json:"depends_on"`
	Volumes []struct {
		Target   string `json:"target"`
		ReadOnly bool   `json:"read_only"`
	} `json:"volumes"`
	Healthcheck struct {
		Test []string `json:"test"`
	} `json:"healthcheck"`
}

func TestPythonDeploymentEntrypointsRemoved(t *testing.T) {
	for _, name := range []string{"Dockerfile.python", "docker-compose.python.yaml"} {
		if _, err := os.Stat(filepath.Join("..", "..", name)); !os.IsNotExist(err) {
			t.Fatal("retired Python deployment entrypoint exists", name, err)
		}
	}
}

// Opt-in output from the real Docker Compose parser, never a replacement YAML
// parser that merely assumes how anchors/interpolation/overrides will merge.
func TestActualComposeSQLiteSelection(t *testing.T) {
	dir := os.Getenv("FRONTIERCLOUD_TEST_COMPOSE_JSON_DIR")
	if dir == "" {
		t.Skip("actual Compose configurations not selected")
	}
	data, err := os.ReadFile(filepath.Join(dir, "sqlite.json"))
	if err != nil || len(data) > 4*1024*1024 {
		t.Fatal("bounded real Compose output required", err)
	}
	var spec struct {
		Name     string                    `json:"name"`
		Services map[string]composeService `json:"services"`
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Name == "" {
		t.Fatal("project identity missing")
	}
	cache := spec.Services["redis"]
	memory, memoryErr := cache.MemoryLimit.Int64()
	if memoryErr != nil || memory != 256*1024*1024 || !reflect.DeepEqual(cache.Command, []string{"redis-server", "--appendonly", "yes", "--maxmemory", "128mb", "--maxmemory-policy", "noeviction"}) {
		t.Fatal("Redis memory/security-counter eviction boundary changed", cache)
	}
	for _, name := range []string{"web", "secrets-init", "media-init"} {
		s, ok := spec.Services[name]
		if !ok || strings.Contains(strings.ToLower(s.Image), "python") || len(s.Command) != 1 {
			t.Fatal("native service contract", name, s)
		}
		want := map[string]string{"web": "serve", "secrets-init": "init-secrets", "media-init": "init-media"}[name]
		if s.Command[0] != want {
			t.Fatal("service delegates to a script", name)
		}
		if s.Image != "frontiercloud-plain-web:local" {
			t.Fatal("unexpected runtime image", name, s.Image)
		}
	}
	if spec.Services["secrets-init"].Build.Dockerfile != "Dockerfile" || spec.Services["nginx"].Build.Dockerfile != "nginx/Dockerfile" || spec.Services["nginx"].Image != "frontiercloud-plain-nginx:local" {
		t.Fatal("missing local source builds")
	}
	web := spec.Services["web"]
	if _, found := spec.Services["updater"]; found {
		t.Fatal("retired updater deployed")
	}
	if web.User != "10001:10001" || len(web.CapAdd) != 0 || !reflect.DeepEqual(web.CapDrop, []string{"ALL"}) {
		t.Fatal("native Web privilege boundary changed")
	}
	for _, service := range spec.Services {
		for _, volume := range service.Volumes {
			if volume.Target == "/run/frontiercloud-updater" || volume.Target == "/var/run/docker.sock" || volume.Target == "/run/frontiercloud-maintenance" {
				t.Fatal("retired updater authority mounted")
			}
		}
	}
	if web.Environment["DB_TYPE"] != "sqlite" || web.Environment["SQLITE_PATH"] != "/app/data/frontiercloud.db" || web.Environment["DATA_ROOT"] != "/app/data" {
		t.Fatal("selected store/data volume mismatch")
	}
	if !reflect.DeepEqual(web.Healthcheck.Test, []string{"CMD", "/app/frontiercloud", "healthcheck"}) {
		t.Fatal("health probe delegates outside native binary")
	}
	_, mysql := spec.Services["mysql"]
	_, depends := web.DependsOn["mysql"]
	if mysql || depends {
		t.Fatal("SQLite launches/requires MySQL")
	}
}
