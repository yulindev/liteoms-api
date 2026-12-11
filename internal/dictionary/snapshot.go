package dictionary

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"strconv"
	"strings"
)

// Snapshot 仅包含当前可用数据，管理主键不暴露给业务下拉框。
type Snapshot struct {
	DatasetID string         `json:"dataset_id"`
	Revision  string         `json:"revision"`
	Types     []SnapshotType `json:"types"`
}

// SnapshotType 的选项为空时仍表示该类型存在。
type SnapshotType struct {
	Code  string         `json:"code"`
	Name  string         `json:"name"`
	Items []SnapshotItem `json:"items"`
}

// SnapshotItem 是字符串编码选项，排序由服务端稳定输出。
type SnapshotItem struct {
	Code        string `json:"code"`
	Label       string `json:"label"`
	Description string `json:"description"`
	SortOrder   int    `json:"sort_order"`
}

// readSnapshot 所有辅助读取共用同一事务，不返回截断数据。
func readSnapshot(ctx context.Context, q reader) (Snapshot, error) {
	out := Snapshot{Types: []SnapshotType{}}
	var revision uint64
	if err := q.QueryRowContext(ctx, "SELECT dataset_id,revision FROM dictionary_state WHERE id=1").Scan(&out.DatasetID, &revision); err != nil {
		return out, err
	}
	out.Revision = strconv.FormatUint(revision, 10)
	rows, err := q.QueryContext(ctx, "SELECT t.code,t.name,i.code,i.label,i.description,i.sort_order FROM dictionary_types t LEFT JOIN dictionary_items i ON i.type_id=t.id AND i.status='active' WHERE t.status='active' ORDER BY t.sort_order,t.id,i.sort_order,i.id")
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var code, name string
		var itemCode, label, description sql.NullString
		var sort sql.NullInt64
		if err = rows.Scan(&code, &name, &itemCode, &label, &description, &sort); err != nil {
			return out, err
		}
		if len(out.Types) == 0 || out.Types[len(out.Types)-1].Code != code {
			out.Types = append(out.Types, SnapshotType{code, name, []SnapshotItem{}})
		}
		last := &out.Types[len(out.Types)-1]
		if itemCode.Valid {
			last.Items = append(last.Items, SnapshotItem{itemCode.String, label.String, description.String, int(sort.Int64)})
		}
		if len(out.Types) > MaxTypes || len(last.Items) > MaxItems {
			return out, apiutil.Conflict("dictionary_capacity_exceeded", "字典数量超出上限")
		}
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	body, err := json.Marshal(out)
	if err == nil && len(body) > MaxSnapshotBytes {
		err = apiutil.Conflict("dictionary_capacity_exceeded", "字典快照超过体积上限")
	}
	return out, err
}

// Snapshot 返回可校验 ETag 的一致性只读快照，读取权限范围当前是同组织已登录用户。
func (s Service) Snapshot(ctx context.Context, scope string) (Snapshot, string, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return Snapshot{}, "", err
	}
	defer tx.Rollback()
	out, err := readSnapshot(ctx, tx)
	if err != nil {
		return out, "", err
	}
	hash := sha256.Sum256([]byte(out.DatasetID + ":" + scope + ":" + out.Revision))
	tag := "W/\"" + hex.EncodeToString(hash[:]) + "\""
	return out, tag, tx.Commit()
}

// MatchesETag 按 GET 的弱比较语义支持多个候选标记。
func MatchesETag(header, tag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || strings.TrimPrefix(candidate, "W/") == strings.TrimPrefix(tag, "W/") {
			return true
		}
	}
	return false
}
