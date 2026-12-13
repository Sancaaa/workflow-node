package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// WorkflowIRRecord stores one workflow's Intermediate Representation JSON and
// semantic ir_hash per app and workflow file (FN13, OD-59).
type WorkflowIRRecord struct {
	ID        int64  `json:"id"`
	AppID     int64  `json:"app_id"`
	File      string `json:"file"`
	IRJSON    string `json:"ir_json"`
	IRHash    string `json:"ir_hash"`
	UpdatedAt int64  `json:"updated_at"`
	UpdatedBy string `json:"updated_by"`
}

func UpsertWorkflowIR(db *sql.DB, appID int64, file, irJSON, irHash, updatedBy string) (WorkflowIRRecord, error) {
	var err error
	file, err = CleanWorkflowFile(file)
	if err != nil {
		return WorkflowIRRecord{}, err
	}
	if _, err := GetApp(db, appID); err != nil {
		return WorkflowIRRecord{}, err
	}
	now := time.Now().Unix()
	_, err = db.Exec(
		`INSERT INTO workflow_irs (app_id, file, ir_json, ir_hash, updated_at, updated_by)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(app_id, file) DO UPDATE SET
			ir_json = excluded.ir_json,
			ir_hash = excluded.ir_hash,
			updated_at = excluded.updated_at,
			updated_by = excluded.updated_by`,
		appID, file, irJSON, irHash, now, updatedBy)
	if err != nil {
		return WorkflowIRRecord{}, fmt.Errorf("save workflow IR: %w", err)
	}
	return GetWorkflowIR(db, appID, file)
}

func GetWorkflowIR(db *sql.DB, appID int64, file string) (WorkflowIRRecord, error) {
	var rec WorkflowIRRecord
	err := db.QueryRow(
		`SELECT id, app_id, file, ir_json, ir_hash, updated_at, updated_by
		 FROM workflow_irs WHERE app_id = ? AND file = ?`, appID, file).Scan(
		&rec.ID, &rec.AppID, &rec.File, &rec.IRJSON, &rec.IRHash, &rec.UpdatedAt, &rec.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowIRRecord{}, ErrNotFound
	}
	if err != nil {
		return WorkflowIRRecord{}, fmt.Errorf("read workflow IR: %w", err)
	}
	return rec, nil
}

func ListWorkflowIRs(db *sql.DB, appID int64) ([]WorkflowIRRecord, error) {
	rows, err := db.Query(
		`SELECT id, app_id, file, ir_json, ir_hash, updated_at, updated_by
		 FROM workflow_irs WHERE app_id = ? ORDER BY file`, appID)
	if err != nil {
		return nil, fmt.Errorf("list workflow IRs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := []WorkflowIRRecord{}
	for rows.Next() {
		var rec WorkflowIRRecord
		if err := rows.Scan(&rec.ID, &rec.AppID, &rec.File, &rec.IRJSON, &rec.IRHash, &rec.UpdatedAt, &rec.UpdatedBy); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func DeleteWorkflowIR(db *sql.DB, appID int64, file string) error {
	res, err := db.Exec(`DELETE FROM workflow_irs WHERE app_id = ? AND file = ?`, appID, file)
	if err != nil {
		return fmt.Errorf("delete workflow IR: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
