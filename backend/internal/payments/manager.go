// Package payments monitors USDT receipts for the auxiliary notification tool.
package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"sub2api-guardian/backend/internal/store"
	"sub2api-guardian/backend/internal/wecom"
)

type Manager struct {
	st             *store.Store
	client         *http.Client
	wecom          *wecom.Client
	rpcURL, payURL string
	quoteURL       string
	quote          cnyQuote
	nextQuoteFetch time.Time
	mu             sync.Mutex
	status         map[string]string
	cancel         context.CancelFunc
	wg             sync.WaitGroup
}

func New(st *store.Store) *Manager {
	client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Manager{st: st, client: client, wecom: wecom.New(client), rpcURL: "https://bsc-rpc.publicnode.com", payURL: "https://api.binance.com/sapi/v1/pay/transactions", quoteURL: coinGeckoURL, status: map[string]string{}}
}

func (m *Manager) fetch(req *http.Request, out any) error {
	resp, err := m.client.Do(req)
	if err != nil {
		return errors.New("连接上游失败，请检查服务器网络")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s 返回 HTTP %d", req.URL.Hostname(), resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

type View struct {
	store.BinanceSettings
	HasPayKeys bool              `json:"has_pay_keys"`
	Status     map[string]string `json:"status"`
}

func (m *Manager) View() (View, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.st.BinanceMonitor()
	status := make(map[string]string, len(m.status))
	for k, v := range m.status {
		status[k] = v
	}
	view := View{BinanceSettings: cfg.BinanceSettings, HasPayKeys: cfg.APIKey != "" && cfg.APISecret != "", Status: status}
	view.APIKey, view.APISecret = "", ""
	view.WeCom.HasSecret = view.WeCom.Secret != ""
	view.WeCom.Secret = ""
	return view, err
}

func wecomSettings(w store.ScheduledReportWeComSettings) wecom.Settings {
	return wecom.Settings{CorpID: w.CorpID, AgentID: w.AgentID, Secret: w.Secret, Target: w.Target}
}

func (m *Manager) Save(ctx context.Context, input store.BinanceSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.st.BinanceMonitor()
	if err != nil {
		return err
	}
	input.APIKey = strings.TrimSpace(input.APIKey)
	input.APISecret = strings.TrimSpace(input.APISecret)
	input.Address = strings.ToLower(strings.TrimSpace(input.Address))
	if (input.APIKey == "") != (input.APISecret == "") {
		return errors.New("请同时填写 API Key 和 Secret Key")
	}
	if input.APIKey == "" {
		input.APIKey, input.APISecret = cfg.APIKey, cfg.APISecret
	}
	if input.PayEnabled && (input.APIKey == "" || input.APISecret == "") {
		return errors.New("启用 UID 监听需要只读 HMAC API Key 和 Secret Key")
	}
	if (input.BSCEnabled || input.Address != "") && !hexField(input.Address, 40) {
		return errors.New("请输入 0x 开头的 42 位 BSC 收款地址")
	}
	input.WeCom.Secret = strings.TrimSpace(input.WeCom.Secret)
	if input.WeCom.Secret == "" {
		input.WeCom.Secret = cfg.WeCom.Secret
	}
	if err = wecom.Validate(wecomSettings(input.WeCom), input.WeCom.Enabled); err != nil {
		return err
	}
	if input.PayEnabled && (!cfg.PayEnabled || input.APIKey != cfg.APIKey || input.APISecret != cfg.APISecret) {
		now := time.Now().UnixMilli()
		if _, err = m.trades(ctx, input, now-60000, now); err != nil {
			return fmt.Errorf("验证币安 Pay 读取权限失败：%w", err)
		}
		if !cfg.PayEnabled {
			cfg.PayStart, cfg.PayCursor, cfg.PayReviewed = now, now, now
		}
	}
	if input.BSCEnabled && (!cfg.BSCEnabled || cfg.Address != input.Address) {
		cfg.BSCBlock, _, err = m.block(ctx, "finalized")
		if err != nil {
			return fmt.Errorf("读取 BSC 起始区块失败：%w", err)
		}
	}
	cfg.BinanceSettings = input
	return m.st.SaveBinanceBatch(cfg, nil)
}

func safeWeComError(err error) error {
	var network *url.Error
	if errors.As(err, &network) {
		return errors.New("连接企业微信失败，请检查服务器网络")
	}
	return err
}

func (m *Manager) Test(ctx context.Context) error {
	cfg, err := m.st.BinanceMonitor()
	if err != nil {
		return err
	}
	_, err = m.wecom.Send(ctx, wecomSettings(cfg.WeCom), wecom.Text, "币安收款通知 · 企微测试成功")
	return safeWeComError(err)
}

func (m *Manager) Start() {
	if m.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	for _, task := range []struct {
		name     string
		interval time.Duration
		run      func(context.Context) error
	}{
		{"BSC", 15 * time.Second, func(ctx context.Context) error { return m.scan(ctx, false) }},
		{"Binance Pay", time.Minute, func(ctx context.Context) error { return m.scan(ctx, true) }},
		{"企业微信", 5 * time.Second, m.deliver},
	} {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			delay := task.interval
			for ctx.Err() == nil {
				err := task.run(ctx)
				m.mu.Lock()
				if err != nil && ctx.Err() == nil {
					if m.status[task.name] != err.Error() {
						log.Printf("币安收款通知 %s：%v", task.name, err)
					}
					m.status[task.name] = err.Error()
					delay = min(2*delay, 5*time.Minute)
				} else {
					delete(m.status, task.name)
					delay = task.interval
				}
				m.mu.Unlock()
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
			}
		}()
	}
}

func (m *Manager) Stop() {
	if m.cancel != nil {
		m.cancel()
		m.wg.Wait()
	}
}

func (m *Manager) scan(ctx context.Context, pay bool) error {
	cfg, err := m.st.BinanceMonitor()
	if err != nil {
		return err
	}
	var list []store.BinanceReceipt
	var next int64
	var review bool
	if pay {
		if !cfg.PayEnabled {
			return nil
		}
		review = time.Now().UnixMilli()-cfg.PayReviewed >= time.Hour.Milliseconds()
		list, next, err = m.pay(ctx, cfg, review)
	} else {
		if !cfg.BSCEnabled {
			return nil
		}
		list, next, err = m.bsc(ctx, cfg)
	}
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current, err := m.st.BinanceMonitor()
	if err != nil {
		return err
	}
	if pay {
		if !current.PayEnabled || cfg.PayStart != current.PayStart || current.APIKey != cfg.APIKey || current.PayCursor != cfg.PayCursor {
			return nil
		}
		current.PayCursor = next
		if review {
			current.PayReviewed = next
		}
	} else {
		if !current.BSCEnabled || cfg.Address != current.Address || cfg.BSCBlock != current.BSCBlock || next == current.BSCBlock {
			return nil
		}
		current.BSCBlock = next
	}
	return m.st.SaveBinanceBatch(current, list)
}

func (m *Manager) deliver(ctx context.Context) error {
	cfg, err := m.st.BinanceMonitor()
	if err != nil || !cfg.WeCom.Enabled {
		return err
	}
	list, err := m.st.PendingBinanceReceipts()
	if err != nil {
		return err
	}
	settings := wecomSettings(cfg.WeCom)
	settings.CheckDuplicates = true
	for _, item := range list {
		message := item.DeliveryText
		if message == "" {
			message = item.Message + "\n收款编号 " + item.ID + m.currentQuote(ctx).conversion(item.Message)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			message, err = m.st.FreezeBinanceDelivery(item.ID, message)
			if err != nil {
				return err
			}
		}
		_, err = m.wecom.Send(ctx, settings, wecom.Text, message)
		if err != nil {
			return safeWeComError(err)
		}
		if err = m.st.MarkBinanceSent(item.ID); err != nil {
			return err
		}
	}
	return nil
}
