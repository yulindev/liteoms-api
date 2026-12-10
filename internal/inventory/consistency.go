package inventory

import (
	"context"
	"database/sql"
	"fmt"
)

// CheckConsistency 在同一个只读快照中核对数量、终态与金额；只报告，不自动修复。
func CheckConsistency(ctx context.Context, db *sql.DB) ([]string, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	issues := make([]string, 0)
	checks := relationChecks
	for _, check := range checks {
		rows, e := tx.QueryContext(ctx, check.query)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				break
			}
			issues = append(issues, fmt.Sprintf("%s %s: id=%s 期望=满足约束 实际=违反约束", check.code, check.name, id))
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	// 数量报告同时列出稳定代码、对象、期望值和实际值。
	quantityIssues, err := checkQuantities(ctx, tx)
	if err != nil {
		return nil, err
	}
	issues = append(issues, quantityIssues...)
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return issues, nil
}
