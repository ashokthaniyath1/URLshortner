package migrations

import (
	"strings"
	"testing"
)

func TestEmbeddedMigrationsArePaired(t *testing.T) {
	entries, err := files.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir embedded migrations: %v", err)
	}
	ups := make(map[string]struct{})
	downs := make(map[string]struct{})
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".up.sql") {
			ups[strings.TrimSuffix(name, ".up.sql")] = struct{}{}
		} else if strings.HasSuffix(name, ".down.sql") {
			downs[strings.TrimSuffix(name, ".down.sql")] = struct{}{}
		}
	}
	if len(ups) < 5 {
		t.Fatalf("expected at least 5 up migrations, got %d", len(ups))
	}
	for v := range ups {
		if _, ok := downs[v]; !ok {
			t.Fatalf("migration %s.up.sql is missing paired %s.down.sql", v, v)
		}
	}
	for v := range downs {
		if _, ok := ups[v]; !ok {
			t.Fatalf("migration %s.down.sql is missing paired %s.up.sql", v, v)
		}
	}
}
