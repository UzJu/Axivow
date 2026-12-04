package postgres

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestMigrationCompatibility uses production Migrate from the current checkout.
func TestMigrationCompatibility(t *testing.T) {
	portSetting := os.Getenv("AXIVOW_MIGRATION_COMPAT_PORT")
	if portSetting == "" {
		t.Skip("dedicated PostgreSQL fixture not configured")
	}
	port, err := strconv.Atoi(portSetting)
	if err != nil || port <= 0 || port > 65535 {
		t.Fatalf("invalid fixture port %q", portSetting)
	}
	cfg := Config{Host: "127.0.0.1", Port: port, User: "postgres", Database: "postgres", SSLMode: "disable"}
	admin := compatDB(t, cfg)
	directory := compatScalar(t, admin, "SHOW data_directory")
	expected := os.Getenv("AXIVOW_MIGRATION_COMPAT_DATA")
	if expected == "" || !strings.EqualFold(filepath.Clean(expected), filepath.Clean(directory)) {
		t.Fatalf("refusing unrelated fixture: expected %q, got %q", expected, directory)
	}
	final := os.Getenv("AXIVOW_MIGRATION_COMPAT_FINAL_DIR")
	if final == "" {
		final = "../../../migrations"
	}
	cases := []struct{ name, ref, shape, version string }{
		{"empty", "", "f,f,f,f,f", "0"},
		{"baseline", "c07c5232f9ee97a19b06488195b19af71a9060a0", "f,f,f,f,f", "88"},
		{"uninstall_89_90", "36ca20148b9635c01cad9a041a68908b4fa95280", "t,t,t,f,f", "90"},
		{"versions_89", "18423f70ac3ef77f634b42bf2c62b13a51d01c37", "f,f,f,t,t", "89"},
	}
	var freshSchema string
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dbName := fmt.Sprintf("compat_%s_%d", tc.name, os.Getpid())
			compatExec(t, admin, "CREATE DATABASE "+dbName+" TEMPLATE template0")
			compatExec(t, admin, "ALTER DATABASE "+dbName+" SET statement_timeout = '20s'")
			caseCfg := cfg
			caseCfg.Database = dbName
			db := compatDB(t, caseCfg)
			beforeHistory, lastID := "[]", "0"
			beforeEvidence := ""
			if tc.ref != "" {
				if err := Migrate(caseCfg, compatArchive(t, tc.ref)); err != nil {
					t.Fatal(err)
				}
				beforeHistory = compatScalar(t, db, compatHistory)
				lastID = compatScalar(t, db, "SELECT MAX(id) FROM goose_db_version")
				if got := compatScalar(t, db, "SELECT MAX(version_id) FROM goose_db_version WHERE is_applied"); got != tc.version {
					t.Fatalf("starting version=%s want=%s", got, tc.version)
				}
				t.Logf("starting_catalog=%s", compatScalar(t, db, compatSchema))
				compatSeed(t, db, tc.version == "90")
				beforeEvidence = compatScalar(t, db, compatEvidence)
			}
			if shape := compatScalar(t, db, compatShape); shape != tc.shape {
				t.Fatalf("wrong starting schema: %s", shape)
			}
			t.Logf("database=%s ref=%s before_shape=%s before_history=%s", dbName, tc.ref, tc.shape, beforeHistory)
			if err := Migrate(caseCfg, final); err != nil {
				t.Fatal(err)
			}
			if shape := compatScalar(t, db, compatShape); shape != "t,t,t,t,t" {
				t.Errorf("incomplete final schema: %s", shape)
			}
			schema := compatScalar(t, db, compatSchema)
			if tc.name == "empty" {
				freshSchema = schema
			}
			if freshSchema != "" && schema != freshSchema {
				t.Errorf("schema differs from fresh installation: %s", schema)
			}
			if tc.ref != "" {
				if got := compatScalar(t, db, compatHistory+" WHERE id <= "+lastID); got != beforeHistory {
					t.Errorf("starting Goose history changed: %s", got)
				}
				compatCheckEvidence(t, db, beforeEvidence, tc.version == "90")
			}
			afterHistory := compatScalar(t, db, compatHistory)
			t.Logf("final_history=%s final_schema=%s", afterHistory, schema)
			if err := Migrate(caseCfg, final); err != nil {
				t.Fatal(err)
			}
			if got := compatScalar(t, db, compatHistory); got != afterHistory {
				t.Errorf("retry altered Goose history: %s", got)
			}
			if tc.ref != "" {
				compatCheckEvidence(t, db, beforeEvidence, tc.version == "90")
			}
		})
	}
}

func compatArchive(t *testing.T, ref string) string {
	t.Helper()
	dir := t.TempDir()
	archive := filepath.Join(dir, "snapshot.tar")
	if out, err := exec.Command("git", "-C", "../../../..", "archive", "-o", archive, ref, "backend/migrations").CombinedOutput(); err != nil {
		t.Fatalf("git archive: %v: %s", err, out)
	}
	if out, err := exec.Command("tar", "-xf", archive, "-C", dir).CombinedOutput(); err != nil {
		t.Fatalf("extract archive: %v: %s", err, out)
	}
	return filepath.Join(dir, "backend", "migrations")
}

func compatDB(t *testing.T, cfg Config) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func compatExec(t *testing.T, db *sql.DB, statement string) {
	t.Helper()
	if _, err := db.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

func compatScalar(t *testing.T, db *sql.DB, query string) string {
	t.Helper()
	var value string
	if err := db.QueryRow(query).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

const compatHistory = `SELECT COALESCE(jsonb_agg(to_jsonb(g) ORDER BY id), '[]') FROM goose_db_version g`

const compatShape = `SELECT concat_ws(',',
 to_regclass('public.local_uninstall_challenges') IS NOT NULL,
 EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'control_actions' AND column_name = 'uninstall_installation_id'),
 EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'control_actions' AND column_name = 'uninstall_token_hash')
 AND EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'agent_installations' AND column_name = 'last_heartbeat_at'),
 EXISTS (SELECT 1 FROM pg_index WHERE indexrelid = to_regclass('public.runtime_events_endpoint_product_versions_idx') AND indisvalid AND indisready),
 EXISTS (SELECT 1 FROM pg_index WHERE indexrelid = to_regclass('public.runtime_events_endpoint_agent_activity_idx') AND indisvalid AND indisready))`

// Ordering columns by name allows the repair to add them in a different order.
const compatSchema = `SELECT jsonb_build_object(
 'columns', (SELECT jsonb_agg(jsonb_build_array(table_name, column_name, udt_name, is_nullable, column_default) ORDER BY table_name, column_name)
  FROM information_schema.columns WHERE table_schema = 'public' AND table_name IN ('control_actions','agent_installations','local_uninstall_challenges','runtime_events')),
 'constraints', (SELECT jsonb_agg(jsonb_build_array(conname, pg_get_constraintdef(oid)) ORDER BY conname)
  FROM pg_constraint WHERE conrelid = to_regclass('public.local_uninstall_challenges')),
 'indexes', (SELECT jsonb_agg(jsonb_build_array(pg_get_indexdef(indexrelid), indisready, indisvalid) ORDER BY indexrelid::regclass::text) FROM pg_index
  WHERE indrelid = to_regclass('public.runtime_events')))`

const compatEvidence = `SELECT jsonb_build_object(
 'credentials', (SELECT jsonb_agg(jsonb_build_array(installation_id, token_hash) ORDER BY installation_id) FROM agent_installations),
 'original_result', (SELECT result_evidence - 'legacy_uninstall_status' - 'cleanup_verification' FROM control_actions WHERE idempotency_key = 'legacy-finished'),
 'new_action', (SELECT to_jsonb(c) - 'uninstall_installation_id' - 'uninstall_token_hash' FROM control_actions c WHERE idempotency_key = 'postcheck'),
 'dispatch_binding', (SELECT jsonb_build_array(to_jsonb(c)->'uninstall_installation_id', to_jsonb(c)->'uninstall_token_hash') FROM control_actions c WHERE idempotency_key = 'postcheck'),
 'installation_heartbeat', (SELECT to_jsonb(a)->'last_heartbeat_at' FROM agent_installations a WHERE installation_id = 'dispatch'),
 'original_timeline', (SELECT jsonb_agg(to_jsonb(e) ORDER BY id) FROM control_action_events e WHERE event_type <> 'uninstall_legacy_reclassified'),
 'original_audit', (SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM audit_records a WHERE action <> 'endpoint.uninstall_legacy_reclassified'),
 'version_events', (SELECT jsonb_agg(to_jsonb(r) ORDER BY id) FROM runtime_events r))`

const compatCorrection = `SELECT concat_ws(',',
 (SELECT status FROM control_actions WHERE idempotency_key = 'legacy-finished'),
 (SELECT status FROM endpoints WHERE hostname = 'legacy'),
 (SELECT COUNT(*) FROM control_action_events WHERE event_type = 'uninstall_legacy_reclassified' AND payload->>'source' = 'operator_os_postcheck'),
 (SELECT COUNT(*) FROM audit_records WHERE action = 'endpoint.uninstall_legacy_reclassified'))`

func compatSeed(t *testing.T, db *sql.DB, applied90 bool) {
	t.Helper()
	const seed = `
INSERT INTO organizations (id,name) VALUES ('f1000000-0000-4000-8000-000000000001','migration-compat');
INSERT INTO endpoints (id,organization_id,hostname,os,architecture,status) VALUES
 ('f2000000-0000-4000-8000-000000000001','f1000000-0000-4000-8000-000000000001','legacy','linux','amd64','uninstalled'),
 ('f2000000-0000-4000-8000-000000000002','f1000000-0000-4000-8000-000000000001','active','linux','amd64','uninstall_partial');
INSERT INTO agent_installations (organization_id,endpoint_id,installation_id,token_hash) VALUES
 ('f1000000-0000-4000-8000-000000000001','f2000000-0000-4000-8000-000000000001','cleared',NULL),
 ('f1000000-0000-4000-8000-000000000001','f2000000-0000-4000-8000-000000000002','dispatch',repeat('a',64)),
 ('f1000000-0000-4000-8000-000000000001','f2000000-0000-4000-8000-000000000002','reinstalled',repeat('b',64));
INSERT INTO control_actions (id,organization_id,type,target_type,target_id,idempotency_key,status,result_evidence,state_version) VALUES
 ('f3000000-0000-4000-8000-000000000001','f1000000-0000-4000-8000-000000000001','uninstall','endpoint','f2000000-0000-4000-8000-000000000001','legacy-finished','verified','{"source":"operator_os_postcheck","observed_at":"2026-12-04T04:00:00Z","service":"absent"}',3),
 ('f3000000-0000-4000-8000-000000000002','f1000000-0000-4000-8000-000000000001','uninstall','endpoint','f2000000-0000-4000-8000-000000000002','postcheck','partial','{"pending_reboot":true}',3);
INSERT INTO control_action_events (organization_id,action_id,seq,event_type,to_status,actor_type,actor_id,payload) VALUES
 ('f1000000-0000-4000-8000-000000000001','f3000000-0000-4000-8000-000000000001',1,'status_transition','verified','user','fixture-admin','{"source":"operator_os_postcheck","service":"absent"}'),
 ('f1000000-0000-4000-8000-000000000001','f3000000-0000-4000-8000-000000000002',1,'uninstall_operator_report','partial','user','fixture-admin','{"source":"operator_report","report":{"service":"running","files":"pending_reboot"}}');
INSERT INTO audit_records (organization_id,actor_id,actor_type,action,target_type,target_id,result,diff)
 VALUES ('f1000000-0000-4000-8000-000000000001','fixture-admin','user','endpoint.fixture_observation','endpoint','f2000000-0000-4000-8000-000000000002','success','{"operator_observation":"running"}');
INSERT INTO agent_sessions (id,organization_id,endpoint_id,os_user_id,agent_instance_id,agent_product,native_session_id)
 VALUES ('f4000000-0000-4000-8000-000000000001','f1000000-0000-4000-8000-000000000001','f2000000-0000-4000-8000-000000000002','fixture-user','dispatch','codex','fixture-session');
INSERT INTO runtime_events (organization_id,installation_id,endpoint_id,session_id,event_id,sequence,agent_product,surface,native_event_name,source,product_version)
 VALUES ('f1000000-0000-4000-8000-000000000001','dispatch','f2000000-0000-4000-8000-000000000002','f4000000-0000-4000-8000-000000000001','fixture-version-event',1,'codex','cli','SessionStart','agent','1.2.3');`
	compatExec(t, db, seed)
	if applied90 {
		// Seed the actual shape left by 90, using its frozen SQL on the legacy rows.
		// Its DDL already ran, so replay only the correction statements.
		path := filepath.Join(compatArchive(t, "36ca20148b9635c01cad9a041a68908b4fa95280"), "00090_uninstall_operator_reports.sql")
		migration, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, up, ok := strings.Cut(string(migration), "WITH corrected AS (")
		if !ok {
			t.Fatal("missing 90 correction")
		}
		up, _, ok = strings.Cut(up, "-- +goose Down")
		if !ok {
			t.Fatal("missing 90 down marker")
		}
		compatExec(t, db, "WITH corrected AS ("+up)
		compatExec(t, db, `UPDATE control_actions SET uninstall_installation_id='dispatch',uninstall_token_hash=repeat('a',64) WHERE idempotency_key='postcheck';
   UPDATE agent_installations SET last_heartbeat_at='2026-12-04T05:00:00Z' WHERE installation_id='dispatch';
   INSERT INTO local_uninstall_challenges (installation_id,nonce) VALUES ('dispatch',decode(repeat('cd',32),'hex'));`)
	}
}

func compatCheckEvidence(t *testing.T, db *sql.DB, before string, hadNonce bool) {
	t.Helper()
	if got := compatScalar(t, db, compatEvidence); got != before {
		t.Errorf("history or credentials changed: before=%s after=%s", before, got)
	}
	if got := compatScalar(t, db, compatCorrection); got != "partial,uninstall_unconfirmed,1,1" {
		t.Errorf("legacy result correction: %s", got)
	}
	if hadNonce {
		if got := compatScalar(t, db, "SELECT encode(nonce, 'hex') FROM local_uninstall_challenges WHERE installation_id = 'dispatch'"); got != strings.Repeat("cd", 32) {
			t.Errorf("spent challenge changed: %s", got)
		}
	}
}
