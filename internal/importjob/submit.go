package importjob

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/channel"
	"github.com/yulindev/liteoms-api/internal/identity"
	"sort"
)

// Submit 接收整批结构合法的文件；每张订单的数据错误保存到项，不阻止其他项执行。
func (s Service) Submit(ctx context.Context, actor identity.Actor, input SubmitInput) (JobRef, error) {
	var out JobRef
	if err := authorize(actor, "import:submit"); err != nil {
		return out, err
	}
	entries, err := prepare(input)
	if err != nil {
		return out, err
	}
	// 明确协议包含规范化订单顺序；文件名只用于展示，不影响业务请求含义。
	normalized := make([]channel.Payload, 0, len(entries))
	for _, item := range entries {
		normalized = append(normalized, item.Payload)
	}
	protocol := struct {
		StoreID uint64            `json:"store_id"`
		Orders  []channel.Payload `json:"orders"`
	}{input.StoreID, normalized}
	body, err := s.request(ctx, actor, input.RequestID, "submit", 0, protocol, func(tx *sql.Tx) (json.RawMessage, error) {
		var state string
		if err := tx.QueryRowContext(ctx, "SELECT status FROM channel_stores WHERE id=? FOR SHARE", input.StoreID).Scan(&state); err != nil {
			return nil, err
		}
		if state != "active" {
			return nil, apiutil.Conflict("store_inactive", "店铺已停用")
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO import_jobs(store_id,submitted_by,filename) VALUES(?,?,?)", input.StoreID, actor.UserID, input.Filename)
		if err != nil {
			return nil, err
		}
		jobID, err := result.LastInsertId()
		if err != nil {
			return nil, err
		}
		// 相同批次按外部身份排序获取唯一键，减少不同文件反向导入的死锁。
		ordered := append([]entry(nil), entries...)
		sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Payload.ExternalOrderNo < ordered[j].Payload.ExternalOrderNo })
		for _, item := range ordered {
			if err = insertItem(ctx, tx, uint64(jobID), input.StoreID, item); err != nil {
				return nil, err
			}
		}
		response, _ := json.Marshal(JobRef{ID: uint64(jobID)})
		return response, nil
	})
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(body, &out)
	return out, err
}

// insertItem 通过外部唯一键判定事实是否相同，冲突观察不会覆盖原始事实或成功关联。
func insertItem(ctx context.Context, tx *sql.Tx, jobID, storeID uint64, item entry) error {
	state := "pending"
	failure := Failure{}
	var externalID, resolutionID any
	if item.Failure != nil {
		failure = *item.Failure
		state = "failed"
	} else {
		body, _ := json.Marshal(item.Payload)
		hash := item.Payload.Digest()
		_, err := tx.ExecContext(ctx, "INSERT INTO external_orders(store_id,external_order_no,raw_payload,normalized_payload,payload_hash) VALUES(?,?,?,?,?) ON DUPLICATE KEY UPDATE id=LAST_INSERT_ID(id)", storeID, item.Payload.ExternalOrderNo, []byte(item.Raw), body, hash[:])
		if err != nil {
			return err
		}
		var id uint64
		var prior []byte
		var orderID, current sql.NullInt64
		if err = tx.QueryRowContext(ctx, "SELECT id,payload_hash,order_id,current_resolution_id FROM external_orders WHERE store_id=? AND external_order_no=? FOR UPDATE", storeID, item.Payload.ExternalOrderNo).Scan(&id, &prior, &orderID, &current); err != nil {
			return err
		}
		externalID = id
		if !bytes.Equal(prior, hash[:]) {
			state = "failed"
			failure = Failure{Code: "external_content_conflict", Category: "data", Message: "相同店铺订单号对应不同内容，请核对原始订单", Stage: "deduplication"}
		} else {
			if current.Valid {
				resolutionID = current.Int64
			}
			if orderID.Valid {
				state = "succeeded"
			}
		}
	}
	// 无效外部单号仅展示受限文本，避免长字段使整批数据校验失败项无法落表。
	externalNo := item.Payload.ExternalOrderNo
	if len([]rune(externalNo)) > 128 {
		externalNo = string([]rune(externalNo)[:128])
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO import_job_items(job_id,external_order_id,external_order_no,observed_payload,resolution_id,status,error_code,error_category,error_message,error_stage,retryable,needs_resolution) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)", jobID, externalID, externalNo, []byte(item.Raw), resolutionID, state, failure.Code, failure.Category, failure.Message, failure.Stage, failure.Retryable, failure.NeedsResolution)
	return err
}
