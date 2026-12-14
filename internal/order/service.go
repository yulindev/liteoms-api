package order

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

// Service 是 HTTP 手工操作的事务持有者；渠道用例直接调用接受 tx 的创建核心。
type Service struct{ DB *sql.DB }

// requestDigest 显式封装操作协议；业务字段由各固定 DTO 提供，执行者授权能力不参与。
func requestDigest(schema, actor string, target uint64, input any) [32]byte {
	payload := struct {
		Schema string `json:"schema"`
		Actor  string `json:"actor"`
		Target uint64 `json:"target"`
		Input  any    `json:"input"`
	}{schema, actor, target, input}
	body, _ := json.Marshal(payload)
	return sha256.Sum256(body)
}

// transact 原子占用请求并保存首次结果；重复键先回滚再读取不可变响应以释放共享锁。
func (s Service) transact(ctx context.Context, actor identity.Actor, requestID, operation string, target uint64, input any, execute func(*sql.Tx) (MutationResult, error)) (MutationResult, error) {
	var out MutationResult
	if !actor.Valid() || actor.Type != "user" {
		return out, apiutil.Invalid
	}
	// 取消协议新增原因分类，使用独立 V2 摘要，不增加历史摘要回退。
	schema := "liteoms.order." + operation + ".v1"
	if operation == "cancel" {
		schema = "liteoms.order.cancel.v2"
	}
	hash := requestDigest(schema, actor.Key, target, input)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "INSERT INTO order_requests(request_id,request_hash,actor_key,operation) VALUES(?,?,?,?)", requestID, hash[:], actor.Key, operation)
	if err != nil {
		var duplicate *mysql.MySQLError
		if !errors.As(err, &duplicate) || duplicate.Number != 1062 {
			return out, err
		}
		if err = tx.Rollback(); err != nil {
			return out, err
		}
		var prior, body []byte
		if err = s.DB.QueryRowContext(ctx, "SELECT request_hash,response_body FROM order_requests WHERE request_id=?", requestID).Scan(&prior, &body); err != nil {
			return out, err
		}
		if !bytes.Equal(prior, hash[:]) {
			return out, apiutil.Conflict("idempotency_conflict", "请求标识已用于不同内容")
		}
		if len(body) == 0 {
			return out, errors.New("幂等响应不完整")
		}
		err = json.Unmarshal(body, &out)
		return out, err
	}
	out, err = execute(tx)
	if err != nil {
		return MutationResult{}, err
	}
	body, err := json.Marshal(out)
	if err != nil {
		return MutationResult{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE order_requests SET order_id=?,response_body=? WHERE request_id=?", out.Order.ID, body, requestID); err != nil {
		return MutationResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return MutationResult{}, err
	}
	return out, nil
}

// CreateManual 规范化输入并拥有整次创建事务，不接受客户端价格或系统身份。
func (s Service) CreateManual(ctx context.Context, actor identity.Actor, input CreateInput) (MutationResult, error) {
	if !actor.Can("order:create") {
		return MutationResult{}, &apiutil.Error{Status: 403, Code: "forbidden", Message: "没有创建订单权限"}
	}
	input, err := normalizeCreate(input)
	if err != nil {
		return MutationResult{}, err
	}
	return s.transact(ctx, actor, input.RequestID, "create", 0, input, func(tx *sql.Tx) (MutationResult, error) {
		plan := CreatePlan{Source: "manual", WarehouseID: input.WarehouseID, CustomerReference: input.CustomerReference, Remark: input.Remark, Recipient: input.Recipient}
		for _, line := range input.Items {
			plan.Items = append(plan.Items, PlanLine{SKUID: line.SKUID, Quantity: line.Quantity})
		}
		result, err := CreateInTx(ctx, tx, actor, plan, input.RequestID)
		return MutationResult{Order: result}, err
	})
}
