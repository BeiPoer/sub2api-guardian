package payments

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"sub2api-guardian/backend/internal/store"
)

var decimalAmount = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

type payTrade struct {
	OrderType, TransactionID, Currency, Amount string
	TransactionTime                            int64
}

func (m *Manager) trades(ctx context.Context, cfg store.BinanceSettings, from, to int64) ([]payTrade, error) {
	values := url.Values{"timestamp": {strconv.FormatInt(time.Now().UnixMilli(), 10)}, "startTime": {strconv.FormatInt(from, 10)}, "endTime": {strconv.FormatInt(to, 10)}, "limit": {"100"}}
	query := values.Encode()
	mac := hmac.New(sha256.New, []byte(cfg.APISecret))
	mac.Write([]byte(query))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.payURL+"?"+query+"&signature="+hex.EncodeToString(mac.Sum(nil)), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-MBX-APIKEY", cfg.APIKey)
	var result struct {
		Code string
		Data []payTrade
	}
	if err := m.fetch(req, &result); err != nil {
		return nil, err
	}
	if result.Code != "000000" || result.Data == nil {
		return nil, fmt.Errorf("币安 Pay 流水响应异常（%s）", result.Code)
	}
	return result.Data, nil
}

func (m *Manager) pay(ctx context.Context, cfg store.BinanceMonitor, review bool) ([]store.BinanceReceipt, int64, error) {
	lookback := 5 * time.Minute
	if review {
		// 多留一小时覆盖两次补查之间的间隔。
		lookback = 25 * time.Hour
	}
	start := max(cfg.PayStart, cfg.PayCursor-lookback.Milliseconds())
	end := min(time.Now().UnixMilli(), cfg.PayCursor+24*time.Hour.Milliseconds())
	if end < start {
		return nil, cfg.PayCursor, nil
	}
	var receipts []store.BinanceReceipt
	var collect func(int64, int64) error
	collect = func(from, to int64) error {
		items, err := m.trades(ctx, cfg.BinanceSettings, from, to)
		if err != nil {
			return err
		}
		if len(items) >= 100 {
			if from == to {
				return errors.New("同一毫秒的流水达到币安查询上限")
			}
			mid := from + (to-from)/2
			if err := collect(from, mid); err != nil {
				return err
			}
			return collect(mid+1, to)
		}
		for _, item := range items {
			if item.OrderType != "C2C" || item.Currency != "USDT" {
				continue
			}
			if !decimalAmount.MatchString(item.Amount) || item.TransactionID == "" || item.TransactionTime < from || item.TransactionTime > to {
				return errors.New("币安 Pay 流水字段异常")
			}
			if strings.HasPrefix(item.Amount, "-") || strings.Trim(item.Amount, "0.") == "" {
				continue
			}
			receipts = append(receipts, store.BinanceReceipt{ID: "pay:" + item.TransactionID, Message: fmt.Sprintf("币安收款通知 · UID 转账\n到账 %s USDT\n时间 %s\n交易号 %s", item.Amount, time.UnixMilli(item.TransactionTime).Format(time.RFC3339), item.TransactionID)})
		}
		return nil
	}
	err := collect(start, end)
	return receipts, end, err
}
