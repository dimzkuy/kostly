package database_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigration000003FirebaseProfileIdentityFiles(t *testing.T) {
	migrationsDir := filepath.Join("..", "..", "db", "migrations")

	upBytes, err := os.ReadFile(filepath.Join(migrationsDir, "000003_firebase_profile_identity.up.sql"))
	if err != nil {
		t.Fatalf("reading 000003 up migration: %v", err)
	}
	upSQL := string(upBytes)

	if !strings.Contains(upSQL, "ALTER TABLE public.profiles") {
		t.Fatal("up migration must alter public.profiles")
	}
	if !strings.Contains(upSQL, "DROP CONSTRAINT IF EXISTS profiles_id_fkey") {
		t.Fatal("up migration must drop profiles_id_fkey")
	}
	if strings.Contains(strings.ToUpper(upSQL), "CASCADE") {
		t.Fatal("up migration must not use CASCADE when dropping profiles_id_fkey")
	}

	downBytes, err := os.ReadFile(filepath.Join(migrationsDir, "000003_firebase_profile_identity.down.sql"))
	if err != nil {
		t.Fatalf("reading 000003 down migration: %v", err)
	}
	downSQL := string(downBytes)

	if !strings.Contains(downSQL, "ADD CONSTRAINT profiles_id_fkey") {
		t.Fatal("down migration must restore profiles_id_fkey")
	}
	if !strings.Contains(downSQL, "FOREIGN KEY (id) REFERENCES auth.users(id) ON DELETE CASCADE") {
		t.Fatal("down migration must restore REFERENCES auth.users(id) ON DELETE CASCADE")
	}
}
