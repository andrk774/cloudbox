package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/andrk774/cloudbox/internal/antivirus"
	"github.com/andrk774/cloudbox/internal/config"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
)

type auditVersion struct {
	ID, Key, Digest string
	Size            int64
	E2E             bool
}
type auditResult struct {
	ID     string `json:"version_id"`
	Digest string `json:"sha256,omitempty"`
	Status string `json:"status"`
}
type auditScanner interface {
	Scan(context.Context, io.Reader, int64) error
}

// auditVersionContent never interprets client ciphertext as a clean document.
// Storage.Get applies server-side at-rest decryption before the scanner reads.
func auditVersionContent(ctx context.Context, st storage.Storage, scanner auditScanner, version auditVersion) auditResult {
	result := auditResult{ID: version.ID, Status: "unavailable"}
	if version.E2E {
		result.Status = "skipped_e2e"
		return result
	}
	if version.Size < 0 || version.Size > antivirus.MaxBytes {
		result.Status = "skipped_limit"
		return result
	}
	blob, err := st.Get(ctx, version.Key)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			result.Status = "missing"
		}
		return result
	}
	defer blob.Close()
	if blob.Size() != version.Size {
		result.Status = "integrity_error"
		return result
	}
	digest := sha256.New()
	err = scanner.Scan(ctx, io.TeeReader(blob, digest), version.Size)
	switch {
	case errors.Is(err, antivirus.ErrRejected):
		result.Status = "rejected"
	case errors.Is(err, antivirus.ErrTooLarge):
		result.Status = "skipped_limit"
	case err != nil:
		result.Status = "scan_error"
	default:
		result.Digest = hex.EncodeToString(digest.Sum(nil))
		if result.Digest != version.Digest {
			result.Status = "integrity_error"
		} else {
			result.Status = "clean"
		}
	}
	return result
}

// Read-only operator command. No migrations, quarantine, deletion or status writes.
func cmdAuditUploads(ctx context.Context, cfg config.Config, args []string) error {
	flags := flag.NewFlagSet("audit-uploads", flag.ContinueOnError)
	limit := flags.Int("limit", 500, "versions per batch (1..5000)")
	after := flags.String("after", "", "last version UUID from preceding report")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *limit < 1 || *limit > 5000 || (*after != "" && !files.ValidID(*after)) {
		return errors.New("invalid audit batch or cursor")
	}
	database, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer database.Close()
	queryCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := database.BeginTx(queryCtx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(queryCtx, `SELECT v.id::text,v.blob_key,v.size,v.sha256,n.e2e FROM versions v JOIN nodes n ON n.id=v.node_id WHERE ($1='' OR v.id::text>$1) ORDER BY v.id::text LIMIT $2`, *after, *limit+1)
	if err != nil {
		return err
	}
	versions := []auditVersion{}
	for rows.Next() {
		var version auditVersion
		if err = rows.Scan(&version.ID, &version.Key, &version.Size, &version.Digest, &version.E2E); err != nil {
			rows.Close()
			return err
		}
		versions = append(versions, version)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Refuse a typo creating a new empty local data directory during an audit.
	if cfg.Storage == "local" {
		info, err := os.Stat(cfg.DataDir)
		if err != nil || !info.IsDir() {
			return errors.New("existing CloudBox data directory required")
		}
	}
	st, err := openStorage(ctx, cfg, cfg.Storage)
	if err != nil {
		return err
	}
	addr := os.Getenv("MANGO_ANTIVIRUS_ADDR")
	if addr == "" {
		addr = "mango-antivirus:3310"
	}
	scanner := antivirus.Client{Address: addr, Timeout: 45 * time.Second, Limit: antivirus.MaxBytes}
	more := len(versions) > *limit
	if more {
		versions = versions[:*limit]
	}
	items := make([]auditResult, 0, len(versions))
	counts := map[string]int{}
	cursor := *after
	for _, version := range versions {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		result := auditVersionContent(ctx, st, scanner, version)
		items = append(items, result)
		counts[result.Status]++
		cursor = version.ID
	}
	report := struct {
		CheckedAt string         `json:"checked_at"`
		ReadOnly  bool           `json:"read_only"`
		Counts    map[string]int `json:"counts"`
		Items     []auditResult  `json:"items"`
		More      bool           `json:"has_more"`
		Cursor    string         `json:"next_cursor"`
	}{time.Now().UTC().Format(time.RFC3339), true, counts, items, more, cursor}
	if err = json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return fmt.Errorf("audit report: %w", err)
	}
	return nil
}
