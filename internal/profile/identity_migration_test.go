package profile

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"tennisconnect/internal/testutil"
)

func TestMigration000024BackfillsIdentityAndPreservesHistory(t *testing.T) {
	testutil.RequireDB(t)
	ctx := context.Background()
	conn, err := testutil.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, query := range []string{
			"ROLLBACK",
			"SET search_path TO public",
			"DROP SCHEMA IF EXISTS identity_migration CASCADE",
		} {
			if _, err := conn.ExecContext(ctx, query); err != nil {
				t.Errorf("identity migration cleanup %q: %v", query, err)
			}
		}
		if err := conn.Close(); err != nil {
			t.Errorf("close identity migration connection: %v", err)
		}
	})
	if _, err := conn.ExecContext(ctx, "DROP SCHEMA IF EXISTS identity_migration CASCADE; CREATE SCHEMA identity_migration; SET search_path TO identity_migration, public;"); err != nil {
		t.Fatalf("prepare identity migration schema: %v", err)
	}
	migrations, err := filepath.Glob(filepath.Join(testutil.MigrationsDir(), "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(migrations)
	for _, path := range migrations {
		if filepath.Base(path) > "000023_chat_evidence_match.sql" {
			continue
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, string(contents)); err != nil {
			t.Fatalf("apply %s: %v", filepath.Base(path), err)
		}
	}
	var ownerID, targetID string
	if err := conn.QueryRowContext(ctx, `
		INSERT INTO users (email_encrypted, email_lookup_hmac, birth_date, banned_at, ban_category)
		VALUES ('\x01', decode(md5('owner-a') || md5('owner-b'), 'hex'), '1990-01-01', now(), 'inappropriate_photos')
		RETURNING id`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRowContext(ctx, `
		INSERT INTO users (email_encrypted, email_lookup_hmac, birth_date)
		VALUES ('\x02', decode(md5('target-a') || md5('target-b'), 'hex'), '1990-01-01')
		RETURNING id`).Scan(&targetID); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO profiles (user_id, display_name, gender, skill_level, gender_preference, min_age, max_age)
		VALUES ($1, 'Legacy', 'woman', 'intermediate', 'all', 18, 120)`, ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO photos (owner_id, object_key, display_order, moderation_status)
		VALUES ($1, 'photos/legacy.jpg', 1, 'approved')`, ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO reports (reporter_id, target_id, category, details)
		VALUES ($1, $2, 'inappropriate_photos', 'Historical report details')`, ownerID, targetID); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(filepath.Join(testutil.MigrationsDir(), "000024_identity_and_racquets.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, string(contents)); err != nil {
		t.Fatalf("apply identity migration: %v", err)
	}
	var avatarID string
	if err := conn.QueryRowContext(ctx, "SELECT avatar_id FROM profiles WHERE user_id = $1", ownerID).Scan(&avatarID); err != nil {
		t.Fatal(err)
	}
	if avatarID != "portrait-01" {
		t.Fatalf("avatar_id = %q, want portrait-01", avatarID)
	}
	var category string
	if err := conn.QueryRowContext(ctx, "SELECT category FROM reports WHERE reporter_id = $1", ownerID).Scan(&category); err != nil {
		t.Fatal(err)
	}
	if category != "other" {
		t.Fatalf("legacy report category = %q, want other", category)
	}
	var banCategory string
	if err := conn.QueryRowContext(ctx, "SELECT ban_category FROM users WHERE id = $1", ownerID).Scan(&banCategory); err != nil {
		t.Fatal(err)
	}
	if banCategory != "other" {
		t.Fatalf("legacy ban category = %q, want other", banCategory)
	}
	var photoStillDormant bool
	if err := conn.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM photos WHERE owner_id = $1 AND object_key = 'photos/legacy.jpg')", ownerID).Scan(&photoStillDormant); err != nil {
		t.Fatal(err)
	}
	if !photoStillDormant {
		t.Fatal("dormant legacy photo row was removed")
	}
}

func TestSeededIdentityAssetsExist(t *testing.T) {
	testutil.RequireDB(t)
	rows, err := testutil.DB.Query(`
		SELECT asset_path FROM avatars
		UNION ALL
		SELECT icon_path FROM racquets
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	root := filepath.Join(testutil.MigrationsDir(), "..", "web", "static")
	count := 0
	for rows.Next() {
		var assetPath string
		if err := rows.Scan(&assetPath); err != nil {
			t.Fatal(err)
		}
		count++
		if strings.Contains(assetPath, "..") || !strings.HasPrefix(assetPath, "/") {
			t.Fatalf("unsafe seeded asset path %q", assetPath)
		}
		contents, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(assetPath, "/"))))
		if err != nil {
			t.Fatalf("seeded asset %q missing: %v", assetPath, err)
		}
		if !strings.Contains(string(contents), "<svg") {
			t.Fatalf("seeded asset %q is not SVG", assetPath)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count != 15 {
		t.Fatalf("seeded asset count = %d, want 8 avatars + 7 racquets", count)
	}
}
