package files

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
)

// Handle serves /api/sessions/<id>/files/<op>.
func (s *Service) Handle(w http.ResponseWriter, r *http.Request, sid, op string) error {
	cwd := s.SessionCwd(r.Context(), sid)
	q := r.URL.Query()
	writeJSON := func(v any) error {
		b, _ := json.Marshal(v)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
		return nil
	}
	switch {
	case op == "list" && r.Method == http.MethodGet:
		abs, err := s.Resolve(cwd, q.Get("path"))
		if err != nil {
			return err
		}
		res, err := s.List(abs)
		if err != nil {
			return err
		}
		res["cwd"], res["cwdDisplay"] = cwd, s.Display(cwd)
		return writeJSON(res)
	case op == "read" && r.Method == http.MethodGet:
		abs, err := s.Resolve(cwd, q.Get("path"))
		if err != nil {
			return err
		}
		res, err := s.Read(abs, q.Get("known"))
		if err != nil {
			return err
		}
		return writeJSON(res)
	case op == "changes" && r.Method == http.MethodGet:
		res, err := s.Changes(r.Context(), cwd)
		if err != nil {
			return err
		}
		return writeJSON(res)
	case op == "diff" && r.Method == http.MethodGet:
		abs, err := s.Resolve(cwd, q.Get("path"))
		if err != nil {
			return err
		}
		res, err := s.Diff(r.Context(), abs)
		if err != nil {
			return err
		}
		return writeJSON(res)
	case op == "raw" && r.Method == http.MethodGet:
		abs, err := s.Resolve(cwd, q.Get("path"))
		if err != nil {
			return err
		}
		return s.serveRawImage(w, abs)
	case op == "download" && r.Method == http.MethodGet:
		abs, err := s.Resolve(cwd, q.Get("path"))
		if err != nil {
			return err
		}
		return s.serveDownload(w, abs)
	case op == "upload" && r.Method == http.MethodPost:
		dir, err := s.Resolve(cwd, q.Get("dir"))
		if err != nil {
			return err
		}
		res, err := s.Upload(dir, q.Get("name"), q.Get("overwrite") == "1", r.Body)
		if err != nil {
			return err
		}
		return writeJSON(res)
	case op == "check" && r.Method == http.MethodPost:
		var body struct {
			Paths []string `json:"paths"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, bodyCap)).Decode(&body); err != nil {
			return httpErr(http.StatusBadRequest, "Bad JSON", nil)
		}
		if len(body.Paths) > checkCap {
			return httpErr(http.StatusBadRequest, fmt.Sprintf("Send up to %d paths", checkCap), nil)
		}
		results := make([]map[string]any, len(body.Paths))
		for i, p := range body.Paths {
			abs, err := s.Resolve(cwd, p)
			if err != nil {
				results[i] = map[string]any{"type": nil}
				continue
			}
			st, err := os.Stat(abs)
			if err != nil {
				results[i] = map[string]any{"type": nil}
				continue
			}
			typ := any(nil)
			if st.Mode().IsRegular() {
				typ = "file"
			} else if st.IsDir() {
				typ = "dir"
			}
			results[i] = map[string]any{"type": typ, "path": abs}
		}
		return writeJSON(map[string]any{"cwd": cwd, "results": results})
	case op == "save" && r.Method == http.MethodPost:
		var body struct {
			Path    string `json:"path"`
			Version string `json:"version"`
			Text    string `json:"text"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, bodyCap)).Decode(&body); err != nil {
			return httpErr(http.StatusBadRequest, "Bad JSON", nil)
		}
		abs, err := s.Resolve(cwd, body.Path)
		if err != nil {
			return err
		}
		res, err := s.Save(abs, body.Version, body.Text)
		if err != nil {
			return err
		}
		return writeJSON(res)
	default:
		if r.Method == http.MethodGet || r.Method == http.MethodPost {
			return httpErr(http.StatusNotFound, "Not found", nil)
		}
		return httpErr(http.StatusMethodNotAllowed, "Method not allowed", nil)
	}
}

func (s *Service) serveRawImage(w http.ResponseWriter, abs string) error {
	f, st, err := openRegular(abs)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if st.Size() > ImageCap {
		return httpErr(http.StatusRequestEntityTooLarge, "Too large", nil)
	}
	buf, err := io.ReadAll(io.LimitReader(f, ImageCap+1))
	if err != nil {
		return fsErr(err, "file")
	}
	if int64(len(buf)) > ImageCap {
		return httpErr(http.StatusRequestEntityTooLarge, "Too large", nil)
	}
	mime := imageMIME(buf)
	if mime == "" {
		return httpErr(http.StatusUnsupportedMediaType, "Not an image", nil)
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Disposition", "inline")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf)
	return nil
}
