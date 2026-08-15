package cache

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/monorepo-build/monorepo-build/internal/config"
)

type Cache struct {
	rootDir  string
	cfg      config.CacheConfig
	localDir string
	remote   *s3Client
	mu       sync.Mutex
}

type entryMeta struct {
	Hash      string    `json:"hash"`
	Timestamp time.Time `json:"timestamp"`
	Size      int64     `json:"size"`
}

func New(rootDir string, cfg config.CacheConfig) *Cache {
	localDir := cfg.LocalPath
	if !filepath.IsAbs(localDir) {
		localDir = filepath.Join(rootDir, localDir)
	}

	c := &Cache{
		rootDir:  rootDir,
		cfg:      cfg,
		localDir: localDir,
	}

	if cfg.Remote.Endpoint != "" && cfg.Remote.Bucket != "" {
		c.remote = newS3Client(cfg.Remote)
	}

	return c
}

func (c *Cache) Lookup(pkgName, hash string) (bool, error) {
	if found, err := c.localLookup(pkgName, hash); err == nil && found {
		return false, nil
	}

	if c.remote != nil {
		if found, err := c.remoteLookup(pkgName, hash); err == nil && found {
			_ = c.remoteDownload(pkgName, hash)
			return true, nil
		}
	}

	return false, nil
}

func (c *Cache) Store(pkgName, hash, pkgPath string) error {
	if err := c.localStore(pkgName, hash, pkgPath); err != nil {
		return fmt.Errorf("local store: %w", err)
	}

	if c.remote != nil {
		if err := c.remoteUpload(pkgName, hash); err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "  warning: remote cache upload failed: %v\n", err)
		}
	}

	go c.evictIfNeeded()

	return nil
}

func (c *Cache) localLookup(pkgName, hash string) (bool, error) {
	metaPath := c.metaFilePath(pkgName, hash)
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return false, nil
	}
	var meta entryMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return false, nil
	}
	if meta.Hash != hash {
		return false, nil
	}

	outputDir := c.outputDir(pkgName, hash)
	if _, err := os.Stat(outputDir); err != nil {
		return false, nil
	}

	srcDir := filepath.Join(c.rootDir, pkgName)
	if err := copyDir(outputDir, srcDir); err != nil {
		return false, nil
	}

	now := time.Now()
	meta.Timestamp = now
	metaData, _ := json.Marshal(meta)
	_ = os.WriteFile(metaPath, metaData, 0644)

	return true, nil
}

func (c *Cache) localStore(pkgName, hash, pkgPath string) error {
	outputDir := c.outputDir(pkgName, hash)
	_ = os.RemoveAll(outputDir)
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return err
	}

	srcDir := filepath.Join(c.rootDir, pkgPath)
	if err := copyDir(srcDir, outputDir); err != nil {
		return fmt.Errorf("copy output: %w", err)
	}

	meta := entryMeta{
		Hash:      hash,
		Timestamp: time.Now(),
	}
	metaDir := filepath.Dir(c.metaFilePath(pkgName, hash))
	_ = os.MkdirAll(metaDir, 0755)
	metaData, _ := json.Marshal(meta)
	return os.WriteFile(c.metaFilePath(pkgName, hash), metaData, 0644)
}

func (c *Cache) metaFilePath(pkgName, hash string) string {
	return filepath.Join(c.localDir, "meta", pkgName, hash+".json")
}

func (c *Cache) outputDir(pkgName, hash string) string {
	return filepath.Join(c.localDir, "output", pkgName, hash)
}

func (c *Cache) remoteLookup(pkgName, hash string) (bool, error) {
	if c.remote == nil {
		return false, nil
	}
	key := c.remoteKey(pkgName, hash)
	ctx, cancel := context.WithTimeout(context.Background(), c.remoteTimeout())
	defer cancel()
	return c.remote.Exists(ctx, key)
}

func (c *Cache) remoteDownload(pkgName, hash string) error {
	if c.remote == nil {
		return nil
	}
	key := c.remoteKey(pkgName, hash)
	outputDir := c.outputDir(pkgName, hash)
	_ = os.MkdirAll(outputDir, 0755)

	ctx, cancel := context.WithTimeout(context.Background(), c.remoteTimeout())
	defer cancel()
	data, err := c.remote.Get(ctx, key)
	if err != nil {
		return err
	}

	tmpFile := filepath.Join(c.localDir, "tmp", pkgName+"-"+hash+".tar.gz")
	_ = os.MkdirAll(filepath.Dir(tmpFile), 0755)
	if err := os.WriteFile(tmpFile, data, 0644); err != nil {
		return err
	}
	defer os.Remove(tmpFile)

	return extractTarGz(tmpFile, outputDir)
}

func (c *Cache) remoteUpload(pkgName, hash string) error {
	if c.remote == nil {
		return nil
	}
	outputDir := c.outputDir(pkgName, hash)
	tmpFile := filepath.Join(c.localDir, "tmp", pkgName+"-"+hash+".tar.gz")
	_ = os.MkdirAll(filepath.Dir(tmpFile), 0755)
	defer os.Remove(tmpFile)

	if err := createTarGz(outputDir, tmpFile); err != nil {
		return err
	}

	data, err := os.ReadFile(tmpFile)
	if err != nil {
		return err
	}

	key := c.remoteKey(pkgName, hash)
	ctx, cancel := context.WithTimeout(context.Background(), c.remoteTimeout())
	defer cancel()
	return c.remote.Put(ctx, key, data)
}

func (c *Cache) remoteKey(pkgName, hash string) string {
	prefix := c.cfg.Remote.Prefix
	if prefix == "" {
		prefix = "cache/"
	}
	return prefix + pkgName + "/" + hash + ".tar.gz"
}

func (c *Cache) remoteTimeout() time.Duration {
	if c.cfg.Remote.Timeout > 0 {
		return c.cfg.Remote.Timeout
	}
	return 30 * time.Second
}

func (c *Cache) evictIfNeeded() {
	c.mu.Lock()
	defer c.mu.Unlock()

	maxSize := config.DefaultConfig().MaxCacheSizeBytes()
	if c.cfg.MaxSize != "" {
		maxSize = (&config.Config{Cache: config.CacheConfig{MaxSize: c.cfg.MaxSize}}).MaxCacheSizeBytes()
	}

	metaDir := filepath.Join(c.localDir, "meta")
	entries, err := os.ReadDir(metaDir)
	if err != nil {
		return
	}

	type metaEntry struct {
		pkgName   string
		hash      string
		metaPath  string
		timestamp time.Time
		size      int64
	}

	var allEntries []metaEntry
	var totalSize int64

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pkgName := e.Name()
		hashDir := filepath.Join(metaDir, pkgName)
		hashes, err := os.ReadDir(hashDir)
		if err != nil {
			continue
		}
		for _, h := range hashes {
			if h.IsDir() {
				continue
			}
			metaPath := filepath.Join(hashDir, h.Name())
			data, err := os.ReadFile(metaPath)
			if err != nil {
				continue
			}
			var meta entryMeta
			if err := json.Unmarshal(data, &meta); err != nil {
				continue
			}
			outputDir := filepath.Join(c.localDir, "output", pkgName, meta.Hash)
			size := dirSize(outputDir)
			allEntries = append(allEntries, metaEntry{
				pkgName:   pkgName,
				hash:      meta.Hash,
				metaPath:  metaPath,
				timestamp: meta.Timestamp,
				size:      size,
			})
			totalSize += size
		}
	}

	if totalSize <= maxSize {
		return
	}

	sort.Slice(allEntries, func(i, j int) bool {
		return allEntries[i].timestamp.Before(allEntries[j].timestamp)
	})

	for _, e := range allEntries {
		if totalSize <= maxSize {
			break
		}
		_ = os.RemoveAll(filepath.Join(c.localDir, "output", e.pkgName, e.hash))
		_ = os.Remove(e.metaPath)
		totalSize -= e.size
	}
}

func (c *Cache) Clean() error {
	return os.RemoveAll(c.localDir)
}

func (c *Cache) Status() (map[string]interface{}, error) {
	status := make(map[string]interface{})
	status["local_path"] = c.localDir

	if _, err := os.Stat(c.localDir); os.IsNotExist(err) {
		status["initialized"] = false
		return status, nil
	}
	status["initialized"] = true

	totalSize := dirSize(c.localDir)
	status["total_size"] = totalSize

	metaDir := filepath.Join(c.localDir, "meta")
	entries, _ := os.ReadDir(metaDir)
	count := 0
	for _, e := range entries {
		if e.IsDir() {
			hashes, _ := os.ReadDir(filepath.Join(metaDir, e.Name()))
			count += len(hashes)
		}
	}
	status["entry_count"] = count

	if c.remote != nil {
		status["remote"] = map[string]interface{}{
			"endpoint": c.cfg.Remote.Endpoint,
			"bucket":   c.cfg.Remote.Bucket,
		}
	}

	return status, nil
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dst, rel)

		if info.IsDir() {
			name := info.Name()
			if name == "node_modules" || name == ".git" || name == ".monorepo-cache" {
				return filepath.SkipDir
			}
			return os.MkdirAll(dstPath, info.Mode())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dstPath, data, info.Mode())
	})
}

func dirSize(path string) int64 {
	var size int64
	filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	return size
}

type s3Client struct {
	endpoint  string
	bucket    string
	accessKey string
	secretKey string
	region    string
	client    *http.Client
}

func newS3Client(cfg config.RemoteCache) *s3Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &s3Client{
		endpoint:  cfg.Endpoint,
		bucket:    cfg.Bucket,
		accessKey: cfg.AccessKey,
		secretKey: cfg.SecretKey,
		region:    cfg.Region,
		client:    &http.Client{Timeout: timeout},
	}
}

func (s *s3Client) Exists(_ context.Context, key string) (bool, error) {
	urlStr := s.objectURL(key)
	req, err := http.NewRequestWithContext(context.Background(), "HEAD", urlStr, nil)
	if err != nil {
		return false, err
	}
	s.signRequest(req, "HEAD", key, nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	return resp.StatusCode == 200, nil
}

func (s *s3Client) Get(_ context.Context, key string) ([]byte, error) {
	urlStr := s.objectURL(key)
	req, err := http.NewRequestWithContext(context.Background(), "GET", urlStr, nil)
	if err != nil {
		return nil, err
	}
	s.signRequest(req, "GET", key, nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("S3 GET %s: %s", key, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func (s *s3Client) Put(_ context.Context, key string, data []byte) error {
	urlStr := s.objectURL(key)
	req, err := http.NewRequestWithContext(context.Background(), "PUT", urlStr, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	s.signRequest(req, "PUT", key, data)
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("S3 PUT %s: %s", key, resp.Status)
	}
	return nil
}

func (s *s3Client) objectURL(key string) string {
	return fmt.Sprintf("%s/%s/%s", strings.TrimRight(s.endpoint, "/"), s.bucket, key)
}

func (s *s3Client) signRequest(req *http.Request, method, key string, body []byte) {
	now := time.Now().UTC()
	dateStr := now.Format("20060102T150405Z")
	shortDate := now.Format("20060102")

	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("X-Amz-Date", dateStr)
	if s.accessKey != "" {
		req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sha256Sum(body)))
	}

	credentialScope := fmt.Sprintf("%s/%s/s3/aws4_request", shortDate, s.region)

	var headers []string
	for k := range req.Header {
		headers = append(headers, strings.ToLower(k))
	}
	sort.Strings(headers)

	var signedHeaders []string
	for _, h := range headers {
		signedHeaders = append(signedHeaders, h)
	}
	signedHeadersStr := strings.Join(signedHeaders, ";")

	var canonicalHeaders strings.Builder
	for _, h := range signedHeaders {
		canonicalHeaders.WriteString(h)
		canonicalHeaders.WriteString(":")
		vals := req.Header.Values(h)
		for i, v := range vals {
			if i > 0 {
				canonicalHeaders.WriteString(",")
			}
			canonicalHeaders.WriteString(strings.TrimSpace(v))
		}
		canonicalHeaders.WriteString("\n")
	}

	payloadHash := hex.EncodeToString(sha256Sum(body))
	canonicalQueryStr := req.URL.Query().Encode()
	canonicalRequest := strings.Join([]string{
		method,
		req.URL.EscapedPath(),
		canonicalQueryStr,
		canonicalHeaders.String(),
		signedHeadersStr,
		payloadHash,
	}, "\n")

	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		dateStr,
		credentialScope,
		hex.EncodeToString(sha256Sum([]byte(canonicalRequest))),
	}, "\n")

	signingKey := deriveSigningKey(s.secretKey, shortDate, s.region, "s3")
	signature := hex.EncodeToString(hmacSha256(signingKey, []byte(stringToSign)))

	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.accessKey, credentialScope, signedHeadersStr, signature)
	req.Header.Set("Authorization", authHeader)
}

func sha256Sum(data []byte) []byte {
	h := sha256.New()
	h.Write(data)
	return h.Sum(nil)
}

func hmacSha256(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

func deriveSigningKey(secretKey, date, region, service string) []byte {
	kDate := hmacSha256([]byte("AWS4"+secretKey), []byte(date))
	kRegion := hmacSha256(kDate, []byte(region))
	kService := hmacSha256(kRegion, []byte(service))
	kSigning := hmacSha256(kService, []byte("aws4_request"))
	return kSigning
}

func extractTarGz(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		target := filepath.Join(dst, hdr.Name)
		if !isSafePath(dst, target) {
			continue
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, os.FileMode(hdr.Mode)); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			outFile, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode))
			if err != nil {
				return err
			}
			if _, err := io.CopyN(outFile, tr, hdr.Size); err != nil {
				outFile.Close()
				return err
			}
			outFile.Close()
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		}
	}
	return nil
}

func isSafePath(base, target string) bool {
	absBase, _ := filepath.Abs(base)
	absTarget, _ := filepath.Abs(target)
	return strings.HasPrefix(absTarget, absBase)
}

func createTarGz(src, dst string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()

	gzw := gzip.NewWriter(f)
	defer gzw.Close()

	tw := tar.NewWriter(gzw)
	defer tw.Close()

	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}

		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}

		name := info.Name()
		if name == "node_modules" || name == ".git" || name == ".monorepo-cache" || name == "dist" || name == "build" || name == "target" {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)

		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}

		if !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if _, err := tw.Write(data); err != nil {
				return err
			}
		}

		return nil
	})
}
