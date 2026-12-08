package store

import "encoding/json"

type BinanceSettings struct {
	PayEnabled bool                         `json:"pay_enabled"`
	APIKey     string                       `json:"api_key"`
	APISecret  string                       `json:"api_secret"`
	BSCEnabled bool                         `json:"bsc_enabled"`
	Address    string                       `json:"address"`
	WeCom      ScheduledReportWeComSettings `json:"wecom"`
}

type BinanceMonitor struct {
	BinanceSettings
	PayStart    int64
	PayCursor   int64
	PayReviewed int64
	BSCBlock    int64
}

type BinanceReceipt struct{ ID, Message, DeliveryText string }

func (s *Store) BinanceMonitor() (m BinanceMonitor, err error) {
	err = s.getJSON("binance_monitor", &m)
	if IsNotFound(err) {
		err = nil
	}
	return
}

// 入账及游标在同一事务提交，崩溃后可以从上一批继续。
func (s *Store) SaveBinanceBatch(m BinanceMonitor, receipts []BinanceReceipt) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, receipt := range receipts {
		if _, err := tx.Exec(`INSERT INTO binance_receipts(event_id,message) VALUES(?,?) ON CONFLICT(event_id) DO NOTHING`, receipt.ID, receipt.Message); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`INSERT INTO meta(key,value,updated_at) VALUES('binance_monitor',?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, string(raw), nowString())
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) PendingBinanceReceipts() ([]BinanceReceipt, error) {
	rows, err := s.db.Query(`SELECT event_id,message,delivery_text FROM binance_receipts WHERE sent=0 ORDER BY rowid LIMIT 25`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []BinanceReceipt
	for rows.Next() {
		var item BinanceReceipt
		if err := rows.Scan(&item.ID, &item.Message, &item.DeliveryText); err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

// FreezeBinanceDelivery preserves the first valuation across retries and restarts.
func (s *Store) FreezeBinanceDelivery(id, message string) (string, error) {
	var frozen string
	err := s.db.QueryRow(`UPDATE binance_receipts
		SET delivery_text=CASE WHEN delivery_text='' THEN ? ELSE delivery_text END
		WHERE event_id=? RETURNING delivery_text`, message, id).Scan(&frozen)
	return frozen, err
}

func (s *Store) MarkBinanceSent(id string) error {
	_, err := s.db.Exec(`UPDATE binance_receipts SET sent=1 WHERE event_id=?`, id)
	return err
}
