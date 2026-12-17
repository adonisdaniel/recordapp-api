package dotenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	content := strings.Join([]string{
		"# comentario",
		"",
		"APP_ENV=development",
		"export PORT=9090",
		"DATABASE_URL=file:./data/test.db?_pragma=busy_timeout(5000)",
		"QUOTED=\"hola mundo\" # comentario fuera de comillas",
		"SINGLE='valor con # y espacios'",
		"INLINE=valor # comentario en línea",
		"EMPTY=",
		"ALREADY=desde-archivo",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{"APP_ENV", "PORT", "DATABASE_URL", "QUOTED", "SINGLE", "INLINE", "EMPTY"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ALREADY", "desde-entorno")

	if err := Load(path); err != nil {
		t.Fatalf("Load: %v", err)
	}

	expected := map[string]string{
		"APP_ENV":      "development",
		"PORT":         "9090",
		"DATABASE_URL": "file:./data/test.db?_pragma=busy_timeout(5000)",
		"QUOTED":       "hola mundo",
		"SINGLE":       "valor con # y espacios",
		"INLINE":       "valor",
		"EMPTY":        "",
		"ALREADY":      "desde-entorno",
	}
	for key, want := range expected {
		if got := os.Getenv(key); got != want {
			t.Errorf("%s = %q, se esperaba %q", key, got, want)
		}
	}
}

func TestLoadMissingFileIsIgnored(t *testing.T) {
	if err := Load(filepath.Join(t.TempDir(), "no-existe.env")); err != nil {
		t.Fatalf("un archivo ausente no debe ser un error: %v", err)
	}
}

func TestLoadRejectsMalformedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("esto-no-es-una-asignacion\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Load(path); err == nil {
		t.Fatal("se esperaba error con una línea inválida")
	}
}
