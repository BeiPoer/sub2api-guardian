package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newUploadKey(t *testing.T, h http.Handler) string {
	t.Helper()
	res := doJSON(t, h, "POST", "/api/uploads/key", nil)
	var resp struct {
		Key string `json:"api_key"`
	}
	if res.Code != 200 || res.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(res.Body.Bytes(), &resp) != nil || resp.Key == "" {
		t.Fatal("生成密钥失败")
	}
	return resp.Key
}

func uploadRequest(t *testing.T, endpoint, key string, files ...[]byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, data := range files {
		field, err := form.CreateFormFile("file", "../示例.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := field.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", endpoint, &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	return req
}

func TestUploadRoundTrip(t *testing.T) {
	handler, st := setupAPI(t, &fakeUpstream{})
	server := httptest.NewServer(handler)
	defer server.Close()
	key := newUploadKey(t, handler)
	hash, err := st.UploadKeyHash()
	if err != nil || hash != uploadKeyHash(key) || strings.Contains(hash, key) {
		t.Fatal("密钥未按摘要存储")
	}
	// 文件超过普通 JSON 接口限制，扩展名不能决定响应类型。
	payload := append([]byte("<!doctype html>"), bytes.Repeat([]byte("A"), 2<<20)...)
	res, err := server.Client().Do(uploadRequest(t, server.URL+"/api/upload", key, payload))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var result struct {
		ID   string
		URL  string
		Size int
		Name string
	}
	if res.StatusCode != 201 || json.NewDecoder(res.Body).Decode(&result) != nil ||
		result.ID == "" || result.URL != server.URL+"/uploads/"+result.ID ||
		result.Name != "示例.png" || result.Size != len(payload) {
		t.Fatalf("上传返回 %d %+v", res.StatusCode, result)
	}
	page := doJSON(t, handler, "GET", "/api/uploads", nil)
	if !strings.Contains(page.Body.String(), result.ID) || strings.Contains(page.Body.String(), key) || strings.Contains(page.Body.String(), hash) {
		t.Fatal("上传记录缺失或泄露凭据")
	}
	doJSON(t, handler, "DELETE", "/api/uploads/key", nil)
	get, err := server.Client().Get(result.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer get.Body.Close()
	body, err := io.ReadAll(get.Body)
	if err != nil || !bytes.Equal(body, payload) || get.Header.Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(get.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("下载内容或响应头不正确: %v", get.Header)
	}
	if rec := doJSON(t, handler, "DELETE", "/api/uploads/"+result.ID, nil); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(st.DataDir(), "uploads", result.ID)); !os.IsNotExist(err) {
		t.Fatal("文件未删除")
	}
	if rec := raw(t, handler, "GET", result.URL, nil); rec.Code != 404 {
		t.Fatal("删除后链接仍生效")
	}
}

func TestUploadAccessAndLimits(t *testing.T) {
	h, st := setupAPI(t, &fakeUpstream{})
	check := func(req *http.Request, want int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: %d, want %d, %s", req.URL, rec.Code, want, rec.Body.String())
		}
		return rec.Body.String()
	}
	small := []byte("test")
	check(uploadRequest(t, "/api/upload", "unknown", small), 401)
	key := newUploadKey(t, h)
	req := uploadRequest(t, "/api/upload", "", small)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: testSessionToken})
	check(req, 401)
	check(uploadRequest(t, "/api/uploads", key, small), 401)
	check(uploadRequest(t, "/api/upload", "invalid", small), 401)
	req = uploadRequest(t, "/api/upload", key, small)
	req.Header.Set("Origin", "https://other.example")
	check(req, 403)
	second := newUploadKey(t, h)
	check(uploadRequest(t, "/api/upload", key, small), 401)
	check(uploadRequest(t, "/api/upload", second), 400)
	check(uploadRequest(t, "/api/upload", second, nil), 400)
	check(uploadRequest(t, "/api/upload", second, small, small), 400)
	settings := map[string]any{"max_file_mib": 1, "quota_mib": 1, "public_url": "https://user@files.test"}
	if rec := doJSON(t, h, "PUT", "/api/uploads/settings", settings); rec.Code != 400 {
		t.Fatal("接受了含有凭据的地址")
	}
	settings["public_url"] = "https://files.test/"
	if rec := doJSON(t, h, "PUT", "/api/uploads/settings", settings); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	content := make([]byte, (1<<20)+1)
	copy(content, "\x89PNG\r\n\x1a\n")
	check(uploadRequest(t, "/api/upload", second, content), 413)
	response := check(uploadRequest(t, "/api/upload", second, content[:1<<20]), 201)
	if !strings.Contains(response, "https://files.test/uploads/") {
		t.Fatalf("文件域名未生效: %s", response)
	}
	check(uploadRequest(t, "/api/upload", second, small), 507)
	files, err := os.ReadDir(filepath.Join(st.DataDir(), "uploads"))
	if err != nil || len(files) != 1 {
		t.Fatalf("失败时文件未清理: %v %v", files, err)
	}
	head := raw(t, h, "HEAD", "/uploads/"+files[0].Name(), nil)
	if head.Code != 200 || head.Header().Get("Content-Type") != "image/png" || head.Body.Len() > 0 {
		t.Fatal("图片 HEAD 响应错误")
	}
	doJSON(t, h, "DELETE", "/api/uploads/key", nil)
	check(uploadRequest(t, "/api/upload", second, small), 401)
	doJSON(t, h, "DELETE", "/api/uploads/"+files[0].Name(), nil)
	req = uploadRequest(t, "/api/uploads", "", small)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: testSessionToken})
	check(req, 201)
}
