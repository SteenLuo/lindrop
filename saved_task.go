package main

import (
	"archive/zip"
	"io"
	"net/http"
	"os"
)

func (n *Node) serveSavedTask(w http.ResponseWriter, r *http.Request) {
	n.mu.Lock()
	t := n.cfg.Tasks[r.URL.Query().Get("id")]
	if t == nil || t.Kind == "text" || t.Direction != "in" || t.Status != "done" || len(t.Files) == 0 {
		n.mu.Unlock()
		apiError(w, 404, "找不到已接收的文件")
		return
	}
	files := append([]Meta(nil), t.Files...)
	archive := t.Folder || len(files) > 1
	n.mu.Unlock()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment")
	if !archive {
		stat, err := os.Stat(files[0].Final)
		if err != nil || !stat.Mode().IsRegular() || stat.Size() != files[0].Size {
			apiError(w, 404, "已接收的文件已移动或改变")
			return
		}
		http.ServeFile(w, r, files[0].Final)
		return
	}
	// Check every member before starting an archive response.
	for _, file := range files {
		stat, err := os.Stat(file.Final)
		if err != nil || !stat.Mode().IsRegular() || stat.Size() != file.Size {
			apiError(w, 404, "已接收的文件已移动或改变")
			return
		}
	}
	z := zip.NewWriter(w)
	for _, file := range files {
		item, err := os.Open(file.Final)
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		entry, err := z.CreateHeader(&zip.FileHeader{Name: file.Rel, Method: zip.Store})
		if err == nil {
			_, err = io.CopyN(entry, item, file.Size)
		}
		item.Close()
		if err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	if err := z.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}
