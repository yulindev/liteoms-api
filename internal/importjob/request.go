package importjob

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/identity"
)

// Service 持有导入应用事务，配置由 channel 模块维护，库存只通过订单核心修改。
type Service struct{ DB *sql.DB }

// request 对提交、人工重试和重新解析保存首次结果，不将工作器令牌混入摘要。
func (s Service) request(ctx context.Context, actor identity.Actor, id, operation string, target uint64, payload any, execute func(*sql.Tx) (json.RawMessage, error)) (json.RawMessage, error) {
	permission := "import:" + operation
	if operation == "submit" {
		permission = "import:submit"
	}
	if err := authorize(actor, permission); err != nil {
		return nil, err
	}
	if !apiutil.RequestPattern.MatchString(id) {
		return nil, apiutil.Invalid
	}
	data, _ := json.Marshal(struct {
		Schema  string `json:"schema"`
		Actor   string `json:"actor"`
		Target  uint64 `json:"target"`
		Payload any    `json:"payload"`
	}{"liteoms.import." + operation + ".v1", actor.Key, target, payload})
	hash := sha256.Sum256(data)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "INSERT INTO import_requests(request_id,request_hash,actor_key,operation) VALUES(?,?,?,?)", id, hash[:], actor.Key, operation)
	if err != nil {
		var duplicate *mysql.MySQLError
		if !errors.As(err, &duplicate) || duplicate.Number != 1062 {
			return nil, err
		}
		if err = tx.Rollback(); err != nil {
			return nil, err
		}
		var prior, body []byte
		if err = s.DB.QueryRowContext(ctx, "SELECT request_hash,response_body FROM import_requests WHERE request_id=?", id).Scan(&prior, &body); err != nil {
			return nil, err
		}
		if !bytes.Equal(prior, hash[:]) {
			return nil, apiutil.Conflict("idempotency_conflict", "请求标识已用于不同内容")
		}
		if len(body) == 0 {
			return nil, errors.New("导入响应不完整")
		}
		return json.RawMessage(body), nil
	}
	body, err := execute(tx)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE import_requests SET response_body=? WHERE request_id=?", []byte(body), id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return body, nil
}
