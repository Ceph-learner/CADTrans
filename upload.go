package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func serveUploads(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	// Stream straight into private per-file directories. Avoid a second
	// on-disk copy of large drawings in the system multipart temp folder.
	const maxUpload = 2 << 30
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	rd, err := r.MultipartReader()
	if err != nil {
		writeErr(w, fmt.Errorf("请重新选择 DWG 图纸或术语表"))
		return
	}
	if err := checkInstalledCache(true); err != nil {
		writeErr(w, fmt.Errorf("本次文件均未导入。%w", err))
		return
	}
	paths, err := saveUploads(rd, uploadDirectory())
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			err = fmt.Errorf("一次导入总量须小于 2 GB，请分批添加")
		}
		writeErr(w, fmt.Errorf("本次文件均未导入。%w", err))
		return
	}
	writeJSON(w, 200, map[string]any{"paths": paths})
}

func saveUploads(rd *multipart.Reader, root string) ([]string, error) {
	if err := ensureFolder(root); err != nil {
		return nil, fmt.Errorf("无法创建暂存目录，请检查权限和可用空间。%w", err)
	}
	paths := []string{}
	var digests []string
	ready := false
	// Only these new, unshared file paths can be rolled back. Never remove
	// an uploads tree that could contain older jobs or concurrent imports.
	defer func() {
		if !ready {
			for _, p := range paths {
				_ = os.Remove(p)
				_ = os.Remove(filepath.Dir(p))
			}
		}
	}()
	for {
		part, err := rd.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("文件传输中断，请重试。%w", err)
		}
		if part.FormName() != "files" || part.FileName() == "" {
			return nil, fmt.Errorf("第 %d 个文件缺少名称", len(paths)+1)
		}
		if len(paths) >= 1000 {
			return nil, fmt.Errorf("请每批最多选择 1000 个文件")
		}
		name := part.FileName()
		if !filepath.IsLocal(name) || strings.ContainsAny(name, `\/:`) || strings.ContainsAny(name, "\x00\r\n") {
			return nil, fmt.Errorf("第 %d 个文件名无效，请改名后重试", len(paths)+1)
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".dwg", ".xlsx", ".xlsm", ".csv", ".tsv", ".txt", ".md", ".markdown":
		default:
			return nil, fmt.Errorf("不支持文件 %s，请选择 DWG 图纸或术语表", name)
		}
		sub, err := os.MkdirTemp(root, "up-")
		if err != nil {
			return nil, fmt.Errorf("暂存 %s 失败。%w", name, err)
		}
		dst := filepath.Join(sub, name)
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			_ = os.Remove(sub)
			return nil, fmt.Errorf("创建文件 %s 失败。%w", name, err)
		}
		paths = append(paths, dst)
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(out, hash), part)
		if e := out.Close(); err == nil {
			err = e
		}
		if err != nil {
			return nil, fmt.Errorf("写入 %s 失败，请检查磁盘空间并重试。%w", name, err)
		}
		if n == 0 {
			return nil, fmt.Errorf("文件 %s 为空，请确认后重新选择", name)
		}
		digests = append(digests, fmt.Sprintf("%x", hash.Sum(nil)))
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("没有收到文件，请重新选择")
	}
	ready = true
	// Publish only after accepting the entire request. A later invalid part
	// must never roll back a copy that another window or job has reused.
	occurrences := make(map[string]int)
	for i, path := range paths {
		key := filepath.Base(path) + "\x00" + digests[i]
		occurrences[key]++
		paths[i] = publishUpload(path, digests[i], occurrences[key])
	}
	return paths, nil
}

// Keep only one cached upload across repeated drops of the same filename and
// bytes. Within a single request keep distinct selections separate. The short
// directory key is just a lookup hint. Re-read the complete file before reuse.
// Never overwrite an older job's source, even if a user has changed it in place.
func publishUpload(fresh, digest string, occurrence int) string {
	name, sub := filepath.Base(fresh), filepath.Dir(fresh)
	root := filepath.Dir(sub)
	if st, err := os.Lstat(root); err != nil || !st.IsDir() || isRedirectedFile(st) {
		return fresh
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d", name, digest, occurrence)))
	bucket := filepath.Join(root, fmt.Sprintf("obj-%x", key[:12]))
	path := filepath.Join(bucket, name)
	st, err := os.Lstat(bucket)
	if os.IsNotExist(err) {
		if os.Rename(sub, bucket) == nil {
			return path
		}
		// May have been published concurrently, or the target may be too long.
		st, err = os.Lstat(bucket)
	}
	if err != nil || !st.IsDir() || isRedirectedFile(st) {
		return fresh
	}
	files, err := os.ReadDir(bucket)
	if err != nil || len(files) != 1 || files[0].Name() != name {
		return fresh
	}
	st, err = os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || isRedirectedFile(st) || !sameFileDigest(path, digest) {
		return fresh
	}
	if os.Remove(fresh) != nil {
		return fresh
	}
	_ = os.Remove(sub)
	return path
}
