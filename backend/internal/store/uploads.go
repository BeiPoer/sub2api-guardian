package store

import "errors"

type UploadSettings struct {
	PublicURL  string `json:"public_url"`
	MaxFileMiB int64  `json:"max_file_mib"`
	QuotaMiB   int64  `json:"quota_mib"`
}

func (s *Store) UploadSettings() (UploadSettings, error) {
	var settings UploadSettings
	err := s.getJSON("upload_settings", &settings)
	if IsNotFound(err) {
		return UploadSettings{MaxFileMiB: 20, QuotaMiB: 2048}, nil
	}
	return settings, err
}

func (s *Store) SaveUploadSettings(settings UploadSettings) error {
	return s.setJSON("upload_settings", settings)
}

// 单独保存摘要，修改容量或域名时不会覆盖已轮换的密钥。
func (s *Store) UploadKeyHash() (string, error) {
	hash, err := s.getMeta("upload_key_hash")
	if IsNotFound(err) {
		return "", nil
	}
	return hash, err
}

func (s *Store) SetUploadKeyHash(hash string) error {
	return s.setMeta("upload_key_hash", hash)
}

type UploadedFile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	CreatedAt   string `json:"created_at"`
}

var ErrUploadQuota = errors.New("上传空间不足，请删除文件或调整总容量")

// 在同一条语句里校验总容量并发布文件，避免并发上传同时占用剩余额度。
func (s *Store) AddUpload(file UploadedFile, quota int64) error {
	result, err := s.db.Exec(`INSERT INTO uploaded_files(id, name, size, content_type, created_at)
		SELECT ?, ?, ?, ?, ? WHERE (SELECT COALESCE(SUM(size), 0) FROM uploaded_files) + ? <= ?`,
		file.ID, file.Name, file.Size, file.ContentType, file.CreatedAt, file.Size, quota)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrUploadQuota
	}
	return err
}

func (s *Store) Upload(id string) (UploadedFile, error) {
	var f UploadedFile
	err := s.db.QueryRow(`SELECT id, name, size, content_type, created_at FROM uploaded_files WHERE id = ?`, id).
		Scan(&f.ID, &f.Name, &f.Size, &f.ContentType, &f.CreatedAt)
	return f, err
}

func (s *Store) DeleteUpload(id string) error {
	_, err := s.db.Exec("DELETE FROM uploaded_files WHERE id = ?", id)
	return err
}

func (s *Store) UploadUsage() (count int, used int64, err error) {
	err = s.db.QueryRow("SELECT COUNT(*), COALESCE(SUM(size), 0) FROM uploaded_files").Scan(&count, &used)
	return
}

func (s *Store) Uploads(limit, offset int) ([]UploadedFile, error) {
	rows, err := s.db.Query(`SELECT id, name, size, content_type, created_at FROM uploaded_files
		ORDER BY rowid DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := []UploadedFile{}
	for rows.Next() {
		var f UploadedFile
		if err := rows.Scan(&f.ID, &f.Name, &f.Size, &f.ContentType, &f.CreatedAt); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}
