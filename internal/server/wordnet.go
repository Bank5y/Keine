package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/Bank5y/keine/internal/dict"
)

// WordNet Layer 2 (#280):
//   - Open English WordNet (CC BY 4.0)
//   - Open Multilingual Wordnet Chinese omw-cmn (Princeton WordNet-style
//     open license; Copyright Francis Bond, Shan Wang, Luís Morgado da Costa)

const (
	defaultWordNetURL = "https://github.com/globalwordnet/english-wordnet/releases/download/2025-edition/english-wordnet-2025-json.zip"
	defaultOMWURL     = "https://github.com/omwn/omw-data/releases/download/v2.0/omw-cmn-2.0.tar.xz"
)

func (s *Server) wordnetState(w http.ResponseWriter, r *http.Request) {
	st, err := s.wordnet.State(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// downloadWordNet fetches OEWN (and optionally OMW Chinese) and imports it in the background.
func (s *Server) downloadWordNet(w http.ResponseWriter, r *http.Request) {
	withOMW := true
	if r.ContentLength != 0 {
		var in struct {
			OMW *bool `json:"omw"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "bad_request", "请求格式不正确")
			return
		} else if err == nil && in.OMW != nil {
			withOMW = *in.OMW
		}
	}
	s.fillWordNet(w, r, "下载或导入 WordNet 时出错", func(ctx context.Context) error {
		return s.fetchWordNet(ctx, withOMW)
	})
}

type uploadedPart struct {
	name string
	file *os.File
}

// uploadWordNet imports manually uploaded OEWN (.zip / .tar.gz / .tar.xz / .json)
// and optional OMW Chinese (.tar.xz / .tar.gz / .zip / .xml) archives.
func (s *Server) uploadWordNet(w http.ResponseWriter, r *http.Request) {
	limit := s.dictionaryLimit()
	r.Body = http.MaxBytesReader(w, r.Body, limit+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "请以 multipart 表单上传 WordNet 词库")
		return
	}
	var oewnParts []uploadedPart
	var omwPart *uploadedPart
	closeAll := func() {
		for _, p := range oewnParts {
			p.file.Close()
		}
		if omwPart != nil {
			omwPart.file.Close()
		}
	}
	defer closeAll()

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if !writeWordNetUploadError(w, r, err) {
			return
		}
		field := part.FormName()
		if field != "oewn" && (field != "omw" || omwPart != nil) {
			continue
		}
		f, err := tempFile(part)
		if err != nil {
			if !writeWordNetUploadError(w, r, err) {
				return
			}
		}
		up := uploadedPart{name: part.FileName(), file: f}
		if field == "oewn" {
			oewnParts = append(oewnParts, up)
		} else {
			omwPart = &up
		}
	}

	if len(oewnParts) == 0 {
		writeError(w, http.StatusBadRequest, "bad_wordnet", "缺少 Open English WordNet 词库文件")
		return
	}

	inputs := make([]dict.WordNetInput, 0, len(oewnParts))
	for _, p := range oewnParts {
		inputs = append(inputs, dict.WordNetInput{Name: p.name, Reader: p.file})
	}
	var omwInput *dict.WordNetInput
	if omwPart != nil {
		omwInput = &dict.WordNetInput{Name: omwPart.name, Reader: omwPart.file}
	}

	data, err := dict.ParseWordNet(inputs, omwInput, limit)
	if !writeWordNetUploadError(w, r, err) {
		return
	}
	s.fillWordNet(w, r, "导入 WordNet 时出错", func(ctx context.Context) error {
		return s.wordnet.ImportData(ctx, data)
	})
}

// writeWordNetUploadError maps WordNet upload/parse errors; returns true when err == nil.
func writeWordNetUploadError(w http.ResponseWriter, r *http.Request, err error) bool {
	var tooBig *http.MaxBytesError
	switch {
	case err == nil:
		return true
	case errors.Is(err, dict.ErrNotWordNet):
		writeError(w, http.StatusBadRequest, "bad_wordnet", "这不是有效的 Open English WordNet JSON 词库包")
	case errors.Is(err, dict.ErrNotOMW):
		writeError(w, http.StatusBadRequest, "bad_omw", "这不是有效的 OMW 中文词网（WN-LMF XML）文件")
	case errors.Is(err, dict.ErrArchiveTooLarge), errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "wordnet_too_large", "词库文件或解压后体积超过了大小上限")
	default:
		slog.Warn("wordnet upload interrupted", "err", err)
		writeError(w, http.StatusBadRequest, "upload_failed", "上传中断，请重试")
	}
	return false
}

func (s *Server) fillWordNet(w http.ResponseWriter, r *http.Request, why string, fill func(context.Context) error) bool {
	return s.fillAsync(w, r, dictFillTarget{
		target:   s.wordnet,
		busyCode: "wordnet_busy",
		busyMsg:  "WordNet 正在下载或导入",
		logLabel: "wordnet not filled",
		why:      why,
		respond:  s.wordnetState,
	}, fill)
}

func (s *Server) fetchWordNet(ctx context.Context, withOMW bool) error {
	limit := s.dictionaryLimit()

	oewnURL := s.opts.WordNetURL
	if oewnURL == "" {
		oewnURL = defaultWordNetURL
	} else if strings.HasSuffix(oewnURL, "/") {
		oewnURL += "english-wordnet-2025-json.zip"
	}

	omwURL := ""
	if withOMW {
		if s.opts.WordNetOMWURL != "" {
			omwURL = s.opts.WordNetOMWURL
			if strings.HasSuffix(omwURL, "/") {
				omwURL += "omw-cmn-2.0.tar.xz"
			}
		} else if s.opts.WordNetURL == "" {
			omwURL = defaultOMWURL
		}
	}

	oewnFile, err := fetchTrackedTemp(ctx, oewnURL, "english-wordnet-2025-json.zip", limit, func(total int64, r io.Reader) io.Reader {
		return s.wordnet.Track("download", "english-wordnet-2025-json.zip", total, r)
	})
	if err != nil {
		return err
	}
	defer oewnFile.Close()

	var omwInput *dict.WordNetInput
	if omwURL != "" {
		omwFile, err := fetchTrackedTemp(ctx, omwURL, "omw-cmn-2.0.tar.xz", limit, func(total int64, r io.Reader) io.Reader {
			return s.wordnet.Track("download", "omw-cmn-2.0.tar.xz", total, r)
		})
		if err != nil {
			return err
		}
		defer omwFile.Close()
		omwInput = &dict.WordNetInput{Name: "omw-cmn-2.0.tar.xz", Reader: omwFile}
	}

	data, err := dict.ParseWordNet([]dict.WordNetInput{{Name: "english-wordnet-2025-json.zip", Reader: oewnFile}}, omwInput, limit)
	if err != nil {
		return err
	}
	return s.wordnet.ImportData(ctx, data)
}
