package payments

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"
)

const coinGeckoURL = "https://api.coingecko.com/api/v3/simple/price?ids=tether&vs_currencies=cny&include_last_updated_at=true"

type cnyQuote struct {
	CNY     json.Number `json:"cny"`
	Updated int64       `json:"last_updated_at"`
}

// Only the WeCom delivery worker accesses the cache.
func (m *Manager) currentQuote(ctx context.Context) cnyQuote {
	now := time.Now()
	if !now.Before(m.nextQuoteFetch) {
		m.nextQuoteFetch = now.Add(time.Minute)
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.quoteURL, nil)
		var data struct{ Tether cnyQuote }
		if err == nil && m.fetch(req, &data) == nil {
			m.quote = data.Tether
		}
	}
	age := time.Since(time.Unix(m.quote.Updated, 0))
	if age < 0 || age > 10*time.Minute {
		return cnyQuote{}
	}
	return m.quote
}

func (q cnyQuote) conversion(message string) string {
	const unavailable = "\n\n人民币折算暂不可用。"
	// Both receipt types, including previously queued receipts, store this amount line.
	_, body, _ := strings.Cut(message, "\n")
	line, _, _ := strings.Cut(body, "\n")
	fields := strings.Fields(line)
	if len(fields) != 3 || fields[0] != "到账" || fields[2] != "USDT" || !decimalAmount.MatchString(fields[1]) {
		return unavailable
	}
	amount, ok := new(big.Rat).SetString(fields[1])
	if !ok || amount.Sign() <= 0 || !decimalAmount.MatchString(q.CNY.String()) {
		return unavailable
	}
	raw, _ := new(big.Rat).SetString(q.CNY.String())
	market := raw.FloatString(2)
	// Calculate with the displayed rate so the customer's equation reproduces the credit.
	rate, _ := new(big.Rat).SetString(market)
	rate.Sub(rate, big.NewRat(20, 100))
	if rate.Sign() <= 0 {
		return unavailable
	}
	total := new(big.Rat).Mul(amount, rate).FloatString(2)
	unitRate := rate.FloatString(2)
	return strings.Join([]string{
		"", "",
		fmt.Sprintf("CoinGecko 市场汇率约 %s 元/USDT（报价时间 %s）。", market, time.Unix(q.Updated, 0).Format(time.RFC3339)),
		fmt.Sprintf("每 USDT 扣除 0.20 元手续费，本次收款折合约 %s 元。", total),
		"", "可复制给客户（中文）",
		fmt.Sprintf("本次充值汇率为 %s 元/USDT，已为您充值 %s × %s = %s 元。", unitRate, fields[1], unitRate, total),
		"", "可复制给客户（英文）",
		fmt.Sprintf("Your top-up rate is CNY %s per USDT. We credited your account with CNY %s (%s USDT × %s CNY/USDT).", unitRate, total, fields[1], unitRate),
	}, "\n")
}
