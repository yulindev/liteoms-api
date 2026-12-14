package access

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"golang.org/x/crypto/bcrypt"
)

// Service 编排授权管理查询及结构写入；MaxDepth 为菜单深度限制，零值采用八层。
type Service struct {
	DB       *sql.DB
	MaxDepth int
}

// Operator 是可信认证入口提供的执行者，不从请求正文读取。
type Operator struct {
	ID uint64
}

// Change 包含写入协议、目标和幂等键；密码等秘密不进入审计正文。
type Change struct {
	RequestID string `json:"request_id"`
	Version   uint64 `json:"version"`
}

// Result 保存首次成功的目标版本，重试时原样返回。
type Result struct {
	ID      uint64 `json:"id"`
	Version uint64 `json:"version"`
}

// forbidden 返回稳定越权错误。
func forbidden() error {
	return &apiutil.Error{Status: 403, Code: "forbidden", Message: "没有操作权限"}
}

// mutate 将授权结构锁、重新鉴权、幂等、审计和修订号纳入同一事务。
// execute 返回结果及可审计的前后表示；secret 使用独立 bcrypt 验证重放，不进入普通摘要或审计。
func (s Service) mutate(ctx context.Context, operator Operator, permission, action string, target uint64, change Change, payload any, secret string, superOnly, navigation bool, execute func(*sql.Tx) (Result, any, any, error)) (Result, error) {
	var out Result
	if !apiutil.RequestPattern.MatchString(change.RequestID) || operator.ID == 0 {
		return out, apiutil.Invalid
	}
	encoded, err := json.Marshal(struct {
		Action  string
		Target  uint64
		Payload any
	}{action, target, payload})
	if err != nil {
		return out, err
	}
	hash := sha256.Sum256(encoded)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	// 全部管理写共用一个锁序，禁止两个并发移动产生环或两次覆盖授权集合。
	var revision uint64
	if err = tx.QueryRowContext(ctx, "SELECT authorization_revision FROM access_state WHERE id=1 FOR UPDATE").Scan(&revision); err != nil {
		return out, err
	}
	var super bool
	if err = tx.QueryRowContext(ctx, "SELECT is_super_admin FROM users WHERE id=? AND status='active'", operator.ID).Scan(&super); err != nil {
		return out, err
	}
	grants, err := LoadGrants(ctx, tx, operator.ID, super)
	if err != nil {
		return out, err
	}
	if !grants.Can(permission) || (superOnly && !super) {
		return out, forbidden()
	}
	var priorHash, body []byte
	var secretHash string
	err = tx.QueryRowContext(ctx, "SELECT request_hash,response_body,COALESCE(secret_hash,'') FROM access_requests WHERE user_id=? AND request_id=?", operator.ID, change.RequestID).Scan(&priorHash, &body, &secretHash)
	if err == nil {
		if !bytes.Equal(priorHash, hash[:]) || (secretHash != "" && bcrypt.CompareHashAndPassword([]byte(secretHash), []byte(secret)) != nil) || (secretHash == "" && secret != "") {
			return out, apiutil.Conflict("request_conflict", "幂等键已用于不同请求")
		}
		err = json.Unmarshal(body, &out)
		return out, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	out, before, after, err := execute(tx)
	if err != nil {
		return out, err
	}
	body, err = json.Marshal(out)
	if err != nil {
		return out, err
	}
	beforeJSON, err := json.Marshal(before)
	if err != nil {
		return out, err
	}
	afterJSON, err := json.Marshal(after)
	if err != nil {
		return out, err
	}
	var secretValue any
	if secret != "" {
		hashed, hashErr := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost)
		if hashErr != nil {
			return out, hashErr
		}
		secretValue = string(hashed)
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO access_requests(user_id,request_id,request_hash,response_body,secret_hash) VALUES(?,?,?,?,?)", operator.ID, change.RequestID, hash[:], body, secretValue); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO access_audit_logs(operator_id,action,resource_id,request_id,before_body,after_body) VALUES(?,?,?,?,?,?)", operator.ID, action, out.ID, change.RequestID, beforeJSON, afterJSON); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE access_state SET authorization_revision=authorization_revision+1,navigation_revision=navigation_revision+? WHERE id=1", navigation); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// checkVersion 防止丢失更新，并限制 JavaScript 安全整数溢出。
func checkVersion(actual, expected uint64) error {
	if actual == 0 || actual != expected || actual >= 9007199254740991 {
		return apiutil.Conflict("version_conflict", "记录已变化，请刷新后重新确认")
	}
	return nil
}
