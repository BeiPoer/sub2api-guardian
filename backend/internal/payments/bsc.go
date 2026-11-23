package payments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"sub2api-guardian/backend/internal/store"
)

const usdt = "0x55d398326f99059ff775485246999027b3197955"
const transfer = "0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef"

func (m *Manager) rpc(ctx context.Context, method string, params []any, out any) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.rpcURL, bytes.NewReader(body))
	if err != nil {
		return errors.New("BSC 节点地址无效")
	}
	req.Header.Set("Content-Type", "application/json")
	var reply struct {
		Result json.RawMessage
		Error  *struct {
			Code    int
			Message string
		}
	}
	if err := m.fetch(req, &reply); err != nil {
		return err
	}
	if reply.Error != nil {
		return fmt.Errorf("BSC %s 返回 %d：%s", method, reply.Error.Code, reply.Error.Message)
	}
	if len(reply.Result) == 0 || string(reply.Result) == "null" {
		return errors.New("BSC 节点未返回结果")
	}
	return json.Unmarshal(reply.Result, out)
}

func quantity(s string) (int64, error) {
	if !strings.HasPrefix(s, "0x") {
		return 0, errors.New("无效的链上数值")
	}
	return strconv.ParseInt(s[2:], 16, 64)
}

func (m *Manager) block(ctx context.Context, tag string) (number, timestamp int64, err error) {
	var header struct{ Number, Timestamp string }
	if err = m.rpc(ctx, "eth_getBlockByNumber", []any{tag, false}, &header); err != nil {
		return
	}
	if number, err = quantity(header.Number); err != nil {
		return
	}
	timestamp, err = quantity(header.Timestamp)
	return
}

func hexField(s string, digits int) bool {
	if len(s) != digits+2 || !strings.HasPrefix(s, "0x") {
		return false
	}
	for _, r := range s[2:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

func (m *Manager) bsc(ctx context.Context, cfg store.BinanceMonitor) ([]store.BinanceReceipt, int64, error) {
	head, _, err := m.block(ctx, "finalized")
	if err != nil || head <= cfg.BSCBlock {
		return nil, cfg.BSCBlock, err
	}
	end := min(head, cfg.BSCBlock+1000)
	toTopic := "0x" + strings.Repeat("0", 24) + cfg.Address[2:]
	filter := map[string]any{"fromBlock": fmt.Sprintf("0x%x", cfg.BSCBlock+1), "toBlock": fmt.Sprintf("0x%x", end), "address": usdt, "topics": []any{transfer, nil, toTopic}}
	var logs []struct {
		Address, Data, BlockNumber, TransactionHash, LogIndex string
		Topics                                                []string
		Removed                                               bool
	}
	if err = m.rpc(ctx, "eth_getLogs", []any{filter}, &logs); err != nil {
		return nil, 0, err
	}
	times := map[string]int64{}
	var receipts []store.BinanceReceipt
	for _, event := range logs {
		if event.Removed || !strings.EqualFold(event.Address, usdt) || len(event.Topics) != 3 || event.Topics[0] != transfer || !strings.EqualFold(event.Topics[2], toTopic) {
			continue
		}
		if strings.EqualFold(event.Topics[1], toTopic) {
			continue
		}
		height, err := quantity(event.BlockNumber)
		if err != nil || height <= cfg.BSCBlock || height > end || !hexField(event.TransactionHash, 64) || !hexField(event.Data, 64) {
			return nil, 0, errors.New("BSC 转账日志格式异常")
		}
		index, err := quantity(event.LogIndex)
		if err != nil {
			return nil, 0, err
		}
		value, _ := new(big.Int).SetString(event.Data[2:], 16)
		if value.Sign() == 0 {
			continue
		}
		ts, ok := times[event.BlockNumber]
		if !ok {
			_, ts, err = m.block(ctx, event.BlockNumber)
			if err != nil {
				return nil, 0, err
			}
			times[event.BlockNumber] = ts
		}
		amount := fmt.Sprintf("%019d", value)
		point := len(amount) - 18
		amount = strings.TrimRight(strings.TrimRight(amount[:point]+"."+amount[point:], "0"), ".")
		hash := strings.ToLower(event.TransactionHash)
		receipts = append(receipts, store.BinanceReceipt{ID: fmt.Sprintf("bsc:%s:%d", hash, index), Message: fmt.Sprintf("币安收款通知 · BSC\n到账 %s USDT\n收款地址 %s\n时间 %s\nhttps://bscscan.com/tx/%s", amount, cfg.Address, time.Unix(ts, 0).Format(time.RFC3339), hash)})
	}
	return receipts, end, nil
}
