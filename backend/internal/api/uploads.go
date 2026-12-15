package api

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sub2api-guardian/backend/internal/store"
)

func uploadError(w http.ResponseWriter, err error) {
	log.Printf("上传服务错误: %v", err)
	writeErrorMessage(w, 500, "上传服务异常，请检查存储空间和服务日志")
}

func uploadKeyHash(key string) string {
	hash := sha256.Sum256([]byte(key))
	return hex.EncodeToString(hash[:])
}

func (s *Server) changeUploadKey(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	var key, hash string
	if r.Method == http.MethodPost {
		key = "up_" + rand.Text() + rand.Text()
		hash = uploadKeyHash(key)
	}
	if err := s.store.SetUploadKeyHash(hash); err != nil {
		uploadError(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"api_key": key})
}

func (s *Server) saveUploadSettings(w http.ResponseWriter, r *http.Request) {
	var settings store.UploadSettings
	if err := decodeBody(r, &settings); err != nil {
		writeError(w, err)
		return
	}
	settings.PublicURL = strings.TrimRight(strings.TrimSpace(settings.PublicURL), "/")
	if settings.PublicURL != "" {
		u, err := url.Parse(settings.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
			u.User != nil || u.Path != "" || strings.ContainsAny(settings.PublicURL, "?#") {
			writeErrorMessage(w, 400, "文件访问地址须为完整的 HTTP 或 HTTPS 站点地址，不含路径、凭据或参数")
			return
		}
	}
	if settings.MaxFileMiB < 1 || settings.MaxFileMiB > 512 || settings.QuotaMiB < settings.MaxFileMiB || settings.QuotaMiB > 1048576 {
		writeErrorMessage(w, 400, "单文件限制为 1–512 MiB，总容量须不小于单文件限制且不超过 1 TiB")
		return
	}
	if err := s.store.SaveUploadSettings(settings); err != nil {
		uploadError(w, err)
		return
	}
	writeJSON(w, 200, settings)
}

func (s *Server) listUploads(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	settings, err := s.store.UploadSettings()
	if err != nil {
		uploadError(w, err)
		return
	}
	hash, err := s.store.UploadKeyHash()
	if err != nil {
		uploadError(w, err)
		return
	}
	count, used, err := s.store.UploadUsage()
	if err != nil {
		uploadError(w, err)
		return
	}
	const pageSize = 20
	page := max(1, min(queryInt(r, "page", 1), (count+pageSize-1)/pageSize))
	files, err := s.store.Uploads(pageSize, (page-1)*pageSize)
	if err != nil {
		uploadError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"settings": settings, "has_key": hash != "", "used_bytes": used,
		"items": files, "total": count, "page": page, "page_size": pageSize,
	})
}

// 外部接口只认上传专用密钥，不接受面板 Cookie。
func (s *Server) externalUpload(w http.ResponseWriter, r *http.Request) {
	scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if strings.EqualFold(scheme, "Bearer") && key != "" {
		hash, err := s.store.UploadKeyHash()
		if err != nil {
			uploadError(w, err)
			return
		}
		if hash != "" && subtle.ConstantTimeCompare([]byte(hash), []byte(uploadKeyHash(key))) == 1 {
			s.uploadFile(w, r)
			return
		}
	}
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeErrorMessage(w, 401, "缺少或无效的上传 API Key")
}

func (s *Server) uploadFile(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	select {
	case s.uploadSlots <- struct{}{}:
		defer func() { <-s.uploadSlots }()
	default:
		writeErrorMessage(w, 429, "同时上传的文件过多，请稍后重试")
		return
	}
	settings, err := s.store.UploadSettings()
	if err != nil {
		uploadError(w, err)
		return
	}
	limit := settings.MaxFileMiB << 20
	// 单独延长已鉴权上传的读取时间。额外空间留给 multipart 边界和字段头。
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Minute))
	r.Body = http.MaxBytesReader(w, r.Body, limit+(64<<10))
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		writeErrorMessage(w, 415, "请使用 multipart/form-data 上传文件")
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		writeErrorMessage(w, 400, "无效的 multipart 请求")
		return
	}
	part, err := reader.NextRawPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		writeErrorMessage(w, 400, "请通过 file 字段上传一个文件")
		return
	}
	name := filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
	if name == "." || name == ".." || name == "/" || strings.TrimSpace(name) == "" ||
		len(name) > 255 || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		writeErrorMessage(w, 400, "文件名无效或超过 255 字节")
		return
	}
	content := bufio.NewReader(part)
	head, _ := content.Peek(512)
	file := store.UploadedFile{ID: rand.Text(), Name: name, ContentType: http.DetectContentType(head)}
	dir := filepath.Join(s.store.DataDir(), "uploads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		uploadError(w, err)
		return
	}
	// 文件名不参与磁盘路径，数据库写入成功前无法通过链接读取。
	path := filepath.Join(dir, file.ID)
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		uploadError(w, err)
		return
	}
	published := false
	defer func() {
		if !published {
			if err := os.Remove(path); err != nil {
				log.Printf("移除未完成上传失败: %v", err)
			}
		}
	}()
	file.Size, err = io.Copy(out, io.LimitReader(content, limit+1))
	closeErr := out.Close()
	var diskErr *os.PathError
	var bodyErr *http.MaxBytesError
	switch {
	case file.Size > limit || errors.As(err, &bodyErr):
		writeErrorMessage(w, 413, fmt.Sprintf("单个文件不能超过 %d MiB", settings.MaxFileMiB))
		return
	case errors.As(err, &diskErr) || closeErr != nil:
		uploadError(w, errors.Join(err, closeErr))
		return
	case err != nil || file.Size == 0:
		writeErrorMessage(w, 400, "文件为空或上传不完整")
		return
	}
	if _, err := reader.NextRawPart(); err != io.EOF {
		writeErrorMessage(w, 400, "每次只能提交一个 file 字段")
		return
	}
	file.CreatedAt = time.Now().Format(time.RFC3339Nano)
	if err := s.store.AddUpload(file, settings.QuotaMiB<<20); err != nil {
		if errors.Is(err, store.ErrUploadQuota) {
			writeErrorMessage(w, 507, err.Error())
		} else {
			uploadError(w, err)
		}
		return
	}
	published = true
	base := settings.PublicURL
	if base == "" {
		scheme := "http"
		if isTLS(r) {
			scheme = "https"
		}
		base = (&url.URL{Scheme: scheme, Host: r.Host}).String()
	}
	writeJSON(w, 201, struct {
		store.UploadedFile
		URL string `json:"url"`
	}{file, base + "/uploads/" + file.ID})
}

func (s *Server) serveUpload(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	file, err := s.store.Upload(r.PathValue("id"))
	if store.IsNotFound(err) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		uploadError(w, err)
		return
	}
	in, err := os.Open(filepath.Join(s.store.DataDir(), "uploads", file.ID))
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		uploadError(w, err)
		return
	}
	defer in.Close()
	// 只允许内容识别出的常用位图内联展示，避免同源执行 HTML、SVG 等内容。
	disposition := "attachment"
	switch file.ContentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		disposition = "inline"
		w.Header().Set("Content-Type", file.ContentType)
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": file.Name}))
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; frame-ancestors 'none'")
	created, _ := time.Parse(time.RFC3339Nano, file.CreatedAt)
	http.ServeContent(w, r, file.Name, created, in)
}

func (s *Server) deleteUpload(w http.ResponseWriter, r *http.Request) {
	file, err := s.store.Upload(r.PathValue("id"))
	if store.IsNotFound(err) {
		writeErrorMessage(w, 404, "文件不存在")
		return
	}
	if err != nil {
		uploadError(w, err)
		return
	}
	if err := os.Remove(filepath.Join(s.store.DataDir(), "uploads", file.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		uploadError(w, err)
		return
	}
	if err := s.store.DeleteUpload(file.ID); err != nil {
		uploadError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
