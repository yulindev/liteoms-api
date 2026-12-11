package dictionary

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"strconv"
)

// Service 持有字典读写入口；HTTP 层校验身份，OperatorID 只来自可信认证。
type Service struct{ DB *sql.DB }

// Save 固定锁顺序：请求占用、全局状态、类型、选项；变更与审计及响应原子提交。
func (s Service) Save(ctx context.Context, operator, parent, id uint64, state bool, input Input) (MutationResult, error) {
	var out MutationResult
	if operator == 0 {
		return out, apiutil.Invalid
	}
	if err := input.validate(parent, id, state); err != nil {
		return out, err
	}
	payload, _ := json.Marshal(struct {
		Schema     string
		Parent, ID uint64
		State      bool
		Input      Input
	}{"liteoms.dictionary.v1", parent, id, state, input})
	hash := sha256.Sum256(payload)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "INSERT INTO dictionary_requests(operator_id,request_id,request_hash) VALUES(?,?,?)", operator, input.RequestID, hash[:])
	if err != nil {
		var duplicate *mysql.MySQLError
		if !errors.As(err, &duplicate) || duplicate.Number != 1062 {
			return out, err
		}
		if err = tx.Rollback(); err != nil {
			return out, err
		}
		var prior, body []byte
		if err = s.DB.QueryRowContext(ctx, "SELECT request_hash,response_body FROM dictionary_requests WHERE operator_id=? AND request_id=?", operator, input.RequestID).Scan(&prior, &body); err != nil {
			return out, err
		}
		if !bytes.Equal(prior, hash[:]) {
			return out, apiutil.Conflict("idempotency_conflict", "请求标识已用于其他内容")
		}
		if len(body) == 0 {
			return out, errors.New("字典请求结果不完整")
		}
		err = json.Unmarshal(body, &out)
		return out, err
	}
	var revision uint64
	if err = tx.QueryRowContext(ctx, "SELECT dataset_id,revision FROM dictionary_state WHERE id=1 FOR UPDATE").Scan(&out.DatasetID, &revision); err != nil {
		return out, err
	}
	if parent != 0 {
		if _, err = readRecord(ctx, tx, 0, parent, true); err != nil {
			return out, err
		}
	}
	var before Record
	if id != 0 {
		before, err = readRecord(ctx, tx, parent, id, true)
		if err != nil {
			return out, err
		}
		if before.Version != *input.ExpectedVersion {
			return out, apiutil.Conflict("dictionary_version_conflict", "字典记录已变化，请重新读取")
		}
		if before.Version >= maxVersion {
			return out, apiutil.Invalid
		}
	}
	changed := id == 0
	if id != 0 {
		if state {
			changed = before.Status != *input.Status
		} else {
			name := before.Name
			if parent != 0 {
				name = before.Label
			}
			target := input.Name
			if parent != 0 {
				target = input.Label
			}
			changed = name != *target || before.Description != *input.Description || before.SortOrder != *input.SortOrder
		}
	}
	action := "edit"
	if state {
		action = *input.Status
	}
	if changed {
		if id == 0 {
			action = "create"
			count := 0
			limit := MaxTypes
			table := "dictionary_types"
			where := ""
			args := []any{}
			if parent != 0 {
				limit = MaxItems
				table = "dictionary_items"
				where = " WHERE type_id=?"
				args = append(args, parent)
			}
			if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+where, args...).Scan(&count); err != nil {
				return out, err
			}
			if count >= limit {
				return out, apiutil.Conflict("dictionary_capacity_exceeded", "字典数量超出上限")
			}
			var result sql.Result
			if parent == 0 {
				result, err = tx.ExecContext(ctx, "INSERT INTO dictionary_types(code,name,description,sort_order) VALUES(?,?,?,?)", *input.Code, *input.Name, *input.Description, *input.SortOrder)
			} else {
				result, err = tx.ExecContext(ctx, "INSERT INTO dictionary_items(type_id,code,label,description,sort_order) VALUES(?,?,?,?,?)", parent, *input.Code, *input.Label, *input.Description, *input.SortOrder)
			}
			if err != nil {
				var duplicate *mysql.MySQLError
				if errors.As(err, &duplicate) && duplicate.Number == 1062 {
					return out, apiutil.Conflict("dictionary_code_conflict", "字典编码已存在")
				}
				return out, err
			}
			created, e := result.LastInsertId()
			if e != nil {
				return out, e
			}
			id = uint64(created)
		} else {
			table := "dictionary_types"
			if parent != 0 {
				table = "dictionary_items"
			}
			if state {
				_, err = tx.ExecContext(ctx, "UPDATE "+table+" SET status=?,version=version+1 WHERE id=?", *input.Status, id)
			} else {
				name, value := "name", input.Name
				if parent != 0 {
					name, value = "label", input.Label
				}
				_, err = tx.ExecContext(ctx, "UPDATE "+table+" SET "+name+"=?,description=?,sort_order=?,version=version+1 WHERE id=?", *value, *input.Description, *input.SortOrder, id)
			}
			if err != nil {
				return out, err
			}
		}
		if revision == ^uint64(0) {
			return out, apiutil.Invalid
		}
		if _, err = tx.ExecContext(ctx, "UPDATE dictionary_state SET revision=revision+1 WHERE id=1"); err != nil {
			return out, err
		}
		revision++
	}
	current, err := readRecord(ctx, tx, parent, id, false)
	if err != nil {
		return out, err
	}
	if parent == 0 {
		out.Type = &current
	} else {
		out.Item = &current
	}
	out.Revision = strconv.FormatUint(revision, 10)
	// 修改后在同一事务内验证全量响应容量，不能保存会导致快照永久不可用的配置。
	if changed {
		if _, err = readSnapshot(ctx, tx); err != nil {
			return out, err
		}
		var prior any
		if action != "create" {
			encoded, e := json.Marshal(before)
			if e != nil {
				return out, e
			}
			prior = string(encoded)
		}
		after, e := json.Marshal(current)
		if e != nil {
			return out, e
		}
		typeID := id
		var itemID any
		if parent != 0 {
			typeID = parent
			itemID = id
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO dictionary_audit_logs(operator_id,request_id,action,type_id,item_id,before_body,after_body) VALUES(?,?,?,?,?,?,?)", operator, input.RequestID, action, typeID, itemID, prior, string(after)); err != nil {
			return out, err
		}
	}
	body, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE dictionary_requests SET response_body=? WHERE operator_id=? AND request_id=?", string(body), operator, input.RequestID); err != nil {
		return out, err
	}
	return out, tx.Commit()
}
