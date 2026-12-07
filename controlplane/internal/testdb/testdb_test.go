package testdb_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

func TestSelectOne(t *testing.T) {
	db := testdb.Open(t)
	if err := db.Ping(); err != nil {
		t.Fatalf("SELECT 1 against %s: %v", db.Name, err)
	}
	t.Logf("SELECT 1 ok: name=%s", db.Name)
}

func TestMissingEnvFailsLoudly(t *testing.T) {
	t.Run("in process", func(t *testing.T) {
		t.Setenv(testdb.EnvVar, "")
		if _, err := testdb.LoadConfig(); !errors.Is(err, testdb.ErrMissingEnv) {
			t.Fatalf("LoadConfig() error = %v, want ErrMissingEnv", err)
		}
		_, err := testdb.LoadConfig()
		if err == nil || !strings.Contains(err.Error(), testdb.EnvVar) {
			t.Fatalf("LoadConfig() error = %v, want it to name %s", err, testdb.EnvVar)
		}
	})

	t.Run("subprocess without the variable", func(t *testing.T) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$", "-test.v")
		cmd.Env = append(withoutEnv(os.Environ(), testdb.EnvVar), "TESTDB_HELPER=missing")
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("helper without %s exited 0; output:\n%s", testdb.EnvVar, out)
		}
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() == 0 {
			t.Fatalf("helper exit error = %v, want non-zero exit", err)
		}
		if !strings.Contains(string(out), testdb.EnvVar) {
			t.Fatalf("helper output does not name %s:\n%s", testdb.EnvVar, out)
		}
	})
}

// TestHelperProcess is never a real test: it only runs work when the parent
// invokes this binary with TESTDB_HELPER set. It exists so the missing-env
// failure can be observed as a real process exit.
func TestHelperProcess(t *testing.T) {
	switch os.Getenv("TESTDB_HELPER") {
	case "":
		t.Skip("subprocess helper; set TESTDB_HELPER to run")
	case "missing":
		db := testdb.NewIsolated(t)
		t.Fatalf("created fixture %q without %s", db.Name, testdb.EnvVar)
	default:
		t.Fatalf("unknown TESTDB_HELPER mode %q", os.Getenv("TESTDB_HELPER"))
	}
}

// TestConcurrentTestsGetDistinctFixtures runs four parallel subtests, each of
// which opens its own fixture, creates a table that exists nowhere else, and
// records its file name. After the parallel group finishes, the parent asserts
// the names are distinct and that each child's teardown removed its file.
func TestConcurrentTestsGetDistinctFixtures(t *testing.T) {
	var (
		mu    sync.Mutex
		names []string
	)
	// The group subtest is not parallel itself, so t.Run returns only after
	// all four parallel children have completed (and run their cleanups).
	t.Run("parallel", func(t *testing.T) {
		for i := 0; i < 4; i++ {
			i := i
			t.Run(fmt.Sprintf("worker_%d", i), func(t *testing.T) {
				t.Parallel()
				db := testdb.NewIsolated(t)
				if err := db.Ping(); err != nil {
					t.Fatalf("SELECT 1 in %q: %v", db.Name, err)
				}
				if _, err := db.Handle.Exec(`CREATE TABLE only_here (id INTEGER NOT NULL PRIMARY KEY, note TEXT)`); err != nil {
					t.Fatalf("create private table in %q: %v", db.Name, err)
				}
				if _, err := db.Handle.Exec(`INSERT INTO only_here (id, note) VALUES (1, 'mine')`); err != nil {
					t.Fatalf("insert private row in %q: %v", db.Name, err)
				}
				var note string
				if err := db.Handle.QueryRow(`SELECT note FROM only_here WHERE id = 1`).Scan(&note); err != nil {
					t.Fatalf("read private row in %q: %v", db.Name, err)
				}
				if note != "mine" {
					t.Fatalf("note in %q = %q, want mine", db.Name, note)
				}
				var own int
				if err := db.Handle.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'only_here'`).Scan(&own); err != nil {
					t.Fatalf("count only_here in %q: %v", db.Name, err)
				}
				if own != 1 {
					t.Fatalf("table only_here visible %d times in %q, want 1", own, db.Name)
				}

				mu.Lock()
				names = append(names, db.Name)
				mu.Unlock()
				t.Logf("fixture identity=%s", db.Name)
			})
		}
	})

	if len(names) != 4 {
		t.Fatalf("recorded %d fixtures, want 4", len(names))
	}
	seen := make(map[string]int, len(names))
	for _, name := range names {
		seen[name]++
	}
	for name, count := range seen {
		if count != 1 {
			t.Fatalf("fixture identity %q used %d times; identities: %v", name, count, seen)
		}
	}

	// Every child has finished and its cleanup ran: the file must be gone.
	for _, name := range names {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("sqlite fixture %q still exists after cleanup (stat err = %v)", name, err)
		}
		t.Logf("teardown verified: sqlite file removed: %s", name)
	}
}

func TestSQLiteFixtureRemovesFile(t *testing.T) {
	var path string
	t.Run("child", func(t *testing.T) {
		db := testdb.NewIsolated(t)
		path = db.Name
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("fixture file %q is not readable while the test runs: %v", path, err)
		}
	})
	if path == "" {
		t.Fatal("child did not record a fixture path")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture file %q still exists after its test finished (stat err = %v)", path, err)
	}
}

func TestParseConfig(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		cfg, err := testdb.ParseConfig("sqlite:./tmp/omo.db")
		if err != nil {
			t.Fatalf("ParseConfig: %v", err)
		}
		if cfg.SQLitePath != "./tmp/omo.db" {
			t.Fatalf("config = %+v", cfg)
		}
	})
	t.Run("empty", func(t *testing.T) {
		if _, err := testdb.ParseConfig("   "); !errors.Is(err, testdb.ErrMissingEnv) {
			t.Fatalf("ParseConfig(blank) error = %v, want ErrMissingEnv", err)
		}
	})
	t.Run("postgres deferred", func(t *testing.T) {
		_, err := testdb.ParseConfig("postgres://u:p@127.0.0.1:5432/omo?sslmode=disable")
		if err == nil || !strings.Contains(err.Error(), testdb.EnvVar) || !strings.Contains(err.Error(), "task 4b") {
			t.Fatalf("ParseConfig(postgres) error = %v, want an error naming %s and task 4b", err, testdb.EnvVar)
		}
	})
}

func TestOpenConfigErrorsNameTheActualProblem(t *testing.T) {
	const (
		missingMsg = "testdb: TEST_DATABASE_URL is unset or empty; set TEST_DATABASE_URL to a sqlite: path"
		schemeMsg  = `testdb: TEST_DATABASE_URL must be a sqlite: path (got "postgres:"); Postgres support is deferred to task 4b`
		emptyMsg   = "testdb: TEST_DATABASE_URL has an empty sqlite: path"
	)

	entryPoints := []struct {
		name string
		run  func(testing.TB)
	}{
		{"Open", func(tb testing.TB) { testdb.Open(tb) }},
		{"NewIsolated", func(tb testing.TB) { testdb.NewIsolated(tb) }},
	}
	cases := []struct {
		name  string
		value string
		unset bool
		want  string
	}{
		{"unset", "", true, missingMsg},
		{"unsupported scheme", "postgres://u:p@127.0.0.1:5432/omo?sslmode=disable", false, schemeMsg},
		{"malformed sqlite url", "sqlite:", false, emptyMsg},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.unset {
				unsetEnv(t, testdb.EnvVar)
			} else {
				t.Setenv(testdb.EnvVar, tc.value)
			}
			for _, ep := range entryPoints {
				if got := fatalfMessage(t, ep.run); got != tc.want {
					t.Fatalf("%s fatal message = %q, want %q", ep.name, got, tc.want)
				}
			}
		})
	}
}

// fatalTB records the first Fatalf instead of failing a real test. Embedding
// testing.TB supplies its unexported method; only Helper and Fatalf are used on
// the fixture's configuration-error paths.
type fatalTB struct {
	testing.TB
	message string
}

type fatalPanic struct{}

func (f *fatalTB) Helper() {}

func (f *fatalTB) Fatalf(format string, args ...any) {
	f.message = fmt.Sprintf(format, args...)
	panic(fatalPanic{})
}

func fatalfMessage(t *testing.T, run func(testing.TB)) (message string) {
	t.Helper()
	fake := &fatalTB{}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(fatalPanic); !ok {
					panic(r)
				}
			}
		}()
		run(fake)
	}()
	return fake.message
}

func unsetEnv(t *testing.T, key string) {
	t.Helper()
	old, had := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(key, old)
			return
		}
		_ = os.Unsetenv(key)
	})
}

func withoutEnv(env []string, key string) []string {
	prefix := strings.ToLower(key) + "="
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(strings.ToLower(kv), prefix) {
			continue
		}
		out = append(out, kv)
	}
	return out
}
