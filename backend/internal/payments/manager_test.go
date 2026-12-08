package payments

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"sub2api-guardian/backend/internal/store"
)

func TestPayReceiptSurvivesRestartAndRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guardian.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m := New(st)
	var txTime int64
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		sig := q.Get("signature")
		q.Del("signature")
		mac := hmac.New(sha256.New, []byte("secret"))
		mac.Write([]byte(q.Encode()))
		if sig != hex.EncodeToString(mac.Sum(nil)) || r.Header.Get("X-MBX-APIKEY") != "key" {
			t.Error("invalid signature")
		}
		trades := []payTrade{}
		if txTime != 0 {
			for i, entry := range []struct{ kind, coin, amount string }{{"C2C", "USDT", "9.75"}, {"C2C", "USDT", "-9.75"}, {"PAY_REFUND", "USDT", "3"}, {"C2C", "BTC", "1"}} {
				trades = append(trades, payTrade{entry.kind, strconv.Itoa(i), entry.coin, entry.amount, txTime})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"code": "000000", "data": trades})
	}))
	defer mock.Close()
	m.payURL = mock.URL
	settings := store.BinanceSettings{PayEnabled: true, APIKey: "key", APISecret: "secret", WeCom: store.ScheduledReportWeComSettings{Enabled: true, CorpID: "corp", AgentID: 1, Secret: "wecom-secret", Target: "user"}}
	if err = m.Save(ctx, settings); err != nil {
		t.Fatal(err)
	}
	view, err := m.View()
	if err != nil || !view.HasPayKeys || !view.WeCom.HasSecret || view.APIKey != "" || view.APISecret != "" || view.WeCom.Secret != "" {
		t.Fatalf("redaction failed: %v", err)
	}
	if err = m.Save(ctx, view.BinanceSettings); err != nil {
		t.Fatal(err)
	}
	txTime = time.Now().UnixMilli()
	if err = m.scan(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m = New(st)
	m.payURL = mock.URL
	if err = m.scan(ctx, true); err != nil {
		t.Fatal(err)
	}
	list, err := st.PendingBinanceReceipts()
	if err != nil || len(list) != 1 || !strings.Contains(list[0].Message, "9.75 USDT") {
		t.Fatalf("pending=%v err=%v", list, err)
	}
	sends := 0
	delivered := map[string]bool{}
	wecomServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cgi-bin/gettoken" {
			fmt.Fprint(w, `{"errcode":0,"access_token":"test","expires_in":7200}`)
			return
		}
		var msg struct {
			DuplicateCheck int `json:"enable_duplicate_check"`
			Interval       int `json:"duplicate_check_interval"`
			Text           struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
			return
		}
		if msg.DuplicateCheck != 1 || msg.Interval != 14400 || !strings.Contains(msg.Text.Content, list[0].ID) {
			t.Error("missing duplicate check or receipt ID")
		}
		delivered[msg.Text.Content] = true
		sends++
		if sends == 1 {
			// 企业微信已经接受消息，但响应不完整。
			fmt.Fprint(w, "{")
			return
		}
		fmt.Fprint(w, `{"errcode":0,"msgid":"ok"}`)
	}))
	defer wecomServer.Close()
	m.wecom.SetBaseURL(wecomServer.URL)
	quoteCalls := 0
	quotes := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		quoteCalls++
		fmt.Fprintf(w, `{"tether":{"cny":6.67,"last_updated_at":%d}}`, time.Now().Unix())
	}))
	defer quotes.Close()
	m.quoteURL = quotes.URL
	if err = m.deliver(ctx); err == nil {
		t.Fatal("expected delivery error")
	}
	// Restart between attempts to verify the exact customer credit was saved.
	m = New(st)
	m.wecom.SetBaseURL(wecomServer.URL)
	m.quoteURL = quotes.URL
	if err = m.deliver(ctx); err != nil {
		t.Fatal(err)
	}
	if err = m.deliver(ctx); err != nil || sends != 2 || len(delivered) != 1 {
		t.Fatalf("sends=%d err=%v", sends, err)
	}
	for message := range delivered {
		if quoteCalls != 1 || !strings.Contains(message, "9.75 × 6.47 = 63.08 元") || !strings.Contains(message, "CNY 63.08") {
			t.Fatal("unexpected conversion or revaluation", message, quoteCalls)
		}
	}
}

func TestPayRotationAndDelayedHistory(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "monitor.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := New(st)
	ctx := context.Background()
	now := time.Now()
	late := now.Add(-20 * time.Minute).UnixMilli()
	recent := now.Add(-20 * time.Second).UnixMilli()
	cfg := store.BinanceMonitor{
		BinanceSettings: store.BinanceSettings{PayEnabled: true, APIKey: "old", APISecret: "old-secret"},
		PayStart:        now.Add(-3 * time.Hour).UnixMilli(), PayCursor: now.Add(-time.Minute).UnixMilli(), PayReviewed: now.Add(-30 * time.Minute).UnixMilli(),
	}
	if err := st.SaveBinanceBatch(cfg, nil); err != nil {
		t.Fatal(err)
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-MBX-APIKEY") != "new" {
			t.Error("expected rotated key")
		}
		from, _ := strconv.ParseInt(r.URL.Query().Get("startTime"), 10, 64)
		to, _ := strconv.ParseInt(r.URL.Query().Get("endTime"), 10, 64)
		rows := []payTrade{}
		for _, ts := range []int64{late, recent} {
			if from <= ts && ts <= to {
				rows = append(rows, payTrade{"C2C", strconv.FormatInt(ts, 10), "USDT", "2.50", ts})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"code": "000000", "data": rows})
	}))
	defer mock.Close()
	m.payURL = mock.URL
	input := cfg.BinanceSettings
	input.APIKey, input.APISecret = "new", "new-secret"
	if err := m.Save(ctx, input); err != nil {
		t.Fatal(err)
	}
	rotated, err := st.BinanceMonitor()
	if err != nil || rotated.PayCursor != cfg.PayCursor || rotated.PayStart != cfg.PayStart {
		t.Fatalf("rotation lost checkpoint: %v", err)
	}
	if err := m.scan(ctx, true); err != nil {
		t.Fatal(err)
	}
	rows, err := st.PendingBinanceReceipts()
	if err != nil || len(rows) != 1 || rows[0].ID != "pay:"+strconv.FormatInt(recent, 10) {
		t.Fatal("missed payment during rotation", rows, err)
	}
	progress, err := st.BinanceMonitor()
	if err != nil {
		t.Fatal(err)
	}
	progress.PayReviewed = now.Add(-time.Hour).UnixMilli()
	if err := st.SaveBinanceBatch(progress, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.scan(ctx, true); err != nil {
		t.Fatal(err)
	}
	rows, err = st.PendingBinanceReceipts()
	if err != nil || len(rows) != 2 || rows[1].ID != "pay:"+strconv.FormatInt(late, 10) {
		t.Fatal("missing delayed payment or duplicated recent payment", rows, err)
	}
	progress, err = st.BinanceMonitor()
	if err != nil || progress.PayReviewed != progress.PayCursor {
		t.Fatal("successful review was not checkpointed", err)
	}
}

func TestBSCFinalizedTransfers(t *testing.T) {
	address := "0x" + strings.Repeat("1", 40)
	topic := "0x" + strings.Repeat("0", 24) + address[2:]
	hash := "0x" + strings.Repeat("a", 64)
	cfg := store.BinanceMonitor{BinanceSettings: store.BinanceSettings{Address: address}, BSCBlock: 10}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch req.Method {
		case "eth_getBlockByNumber":
			if string(req.Params[0]) != `"finalized"` && string(req.Params[0]) != `"0xb"` {
				t.Error("wrong block")
			}
			result = map[string]string{"number": "0xb", "timestamp": "0x1000"}
		case "eth_getLogs":
			var filter struct {
				Address, FromBlock, ToBlock string
				Topics                      []any
			}
			if err := json.Unmarshal(req.Params[0], &filter); err != nil || filter.FromBlock != "0xb" || filter.ToBlock != "0xb" || filter.Address != usdt || len(filter.Topics) != 3 || filter.Topics[2] != topic {
				t.Error("wrong filter")
				return
			}
			logs := []map[string]any{}
			for i, contract := range []string{usdt, usdt, address, usdt} {
				from := "0x" + strings.Repeat("0", 24) + strings.Repeat("2", 40)
				if i == 3 {
					from = topic
				}
				logs = append(logs, map[string]any{"address": contract, "transactionHash": hash, "logIndex": fmt.Sprintf("0x%x", i), "blockNumber": "0xb", "topics": []string{transfer, from, topic}, "data": fmt.Sprintf("0x%064x", 1230000000000000000)})
			}
			result = logs
		}
		json.NewEncoder(w).Encode(map[string]any{"result": result})
	}))
	defer server.Close()
	m := New(nil)
	m.rpcURL = server.URL
	items, cursor, err := m.bsc(context.Background(), cfg)
	if err != nil || cursor != 11 || len(items) != 2 || items[0].ID == items[1].ID || !strings.Contains(items[0].Message, "1.23 USDT") {
		t.Fatalf("batch=%v cursor=%d err=%v", items, cursor, err)
	}
	if got := (cnyQuote{CNY: "6.67"}).conversion(items[0].Message); !strings.Contains(got, "1.23 × 6.47 = 7.96 元") {
		t.Fatal(got)
	}
}

func TestStaleQuote(t *testing.T) {
	m := New(nil)
	m.nextQuoteFetch = time.Now().Add(time.Minute)
	m.quote = cnyQuote{CNY: "6.67", Updated: time.Now().Add(-11 * time.Minute).Unix()}
	if got := m.currentQuote(context.Background()).conversion("币安收款通知\n到账 1 USDT"); !strings.Contains(got, "暂不可用") {
		t.Fatal(got)
	}
}
