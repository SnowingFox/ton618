package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg" // read the size of an uploaded picture
	_ "image/png"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/errkind"
)

// The picture of a person and the logo of an organization (TON-622):
//
//	POST   /api/auth/me/picture           {data}, the image in base64 → the person
//	DELETE /api/auth/me/picture           → the person
//	POST   /api/workspaces/{id}/logo      admins → the organization
//	DELETE /api/workspaces/{id}/logo      admins → the organization
//	GET    /api/pictures/{name}           for everybody who has the address
//
// The desktop app shows pictures on a page from its own disk, without the sign-in, so the address itself is the key: 128
// random bits, new for every picture.
const (
	picturesPath       = "/api/pictures/"
	maxPictureBytes    = 2 << 20
	maxPictureEdge     = 4096
	pictureBlobPrefix  = "pictures/"
	pictureContentRule = "default-src 'none'; sandbox"
)

var (
	pictureNameRe = regexp.MustCompile(`^[0-9a-f]{32}\.(png|jpg)$`)
	pictureTypes  = map[string]string{"png": "image/png", "jpg": "image/jpeg"}
)

func isPublicPicturePath(method, p string) bool {
	name, ok := strings.CutPrefix(p, picturesPath)
	return ok && (method == http.MethodGet || method == http.MethodHead) && pictureNameRe.MatchString(name)
}

// storePicture keeps the image of the request and returns its address. It has answered the request when it returns "".
func (s *Server) storePicture(w http.ResponseWriter, r *http.Request) string {
	if s.blobs == nil {
		writeError(w, http.StatusServiceUnavailable, "blobstore_unavailable", "this server has no storage for pictures")
		return ""
	}
	var in struct {
		Data []byte `json:"data"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPictureBytes*4/3+1024) // base64
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "a picture can be up to 2 MB")
			return ""
		}
		writeError(w, http.StatusBadRequest, "invalid_json", "send the picture in base64")
		return ""
	}
	data := in.Data
	if len(data) > maxPictureBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "a picture can be up to 2 MB")
		return ""
	}
	size, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Width < 1 || size.Height < 1 || size.Width > maxPictureEdge || size.Height > maxPictureEdge {
		writeError(w, http.StatusBadRequest, "validation_error", "use a PNG or JPEG picture")
		return ""
	}
	random, err := secureRandomHex(16)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not store the picture")
		return ""
	}
	name := random + "." + map[string]string{"png": "png", "jpeg": "jpg"}[format]
	if _, err := s.blobs.Put(r.Context(), pictureBlobPrefix+name, bytes.NewReader(data)); err != nil {
		log.Printf("pictures: store: %s", errkind.Of(err))
		writeError(w, http.StatusInternalServerError, "blob_store_failed", "could not store the picture")
		return ""
	}
	return picturesPath + name
}

// dropPicture deletes a picture that nothing shows any more. One from elsewhere, such as GitHub, isn't ours.
func (s *Server) dropPicture(ctx context.Context, address string) {
	name, ours := strings.CutPrefix(address, picturesPath)
	if !ours || s.blobs == nil || !pictureNameRe.MatchString(name) {
		return
	}
	if err := s.blobs.Delete(context.WithoutCancel(ctx), pictureBlobPrefix+name); err != nil && !errors.Is(err, blobstore.ErrNotFound) {
		log.Printf("pictures: delete: %s", errkind.Of(err))
	}
}

func (s *Server) handleGetPicture(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if s.blobs == nil || !pictureNameRe.MatchString(name) {
		writeError(w, http.StatusNotFound, "not_found", "picture not found")
		return
	}
	body, err := s.blobs.Get(r.Context(), pictureBlobPrefix+name)
	if errors.Is(err, blobstore.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "picture not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "blob_read_failed", "could not read the picture")
		return
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, maxPictureBytes+1))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "blob_read_failed", "could not read the picture")
		return
	}
	h := w.Header()
	h.Set("Content-Type", pictureTypes[name[33:]])
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", pictureContentRule)
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
