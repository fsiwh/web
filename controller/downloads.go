package controller

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/model"
	"github.com/fachschaftinformatik/web/storage"
)

func (c *Handler) downloadError(w http.ResponseWriter, r *http.Request, err error, unavailableMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound), errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, model.ErrForbidden):
		http.Error(w, "Melde dich mit einem aktiven, bestätigten Konto an.", http.StatusForbidden)
	case errors.Is(err, model.ErrStorage):
		log.Printf("Storage error: %v", err)
		http.Error(w, unavailableMsg, http.StatusServiceUnavailable)
	default:
		c.serverError(w, err)
	}
}

func (c *Handler) HistoricalDocument(w http.ResponseWriter, r *http.Request) {
	object, err := c.meetings.HistoricalDocumentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		c.downloadError(w, r, err, "Die Datei konnte nicht geladen werden.")
		return
	}
	defer object.Close()
	servePDF(w, r, object, "dokument.pdf")
}

func (c *Handler) Document(w http.ResponseWriter, r *http.Request) {
	internal, err := c.meetings.ResolvePublicID(r.Context(), r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		c.HistoricalDocument(w, r)
		return
	}
	if err != nil {
		c.serverError(w, err)
		return
	}
	p, ok, err := c.meetings.GetContext(r.Context(), internal)
	if err != nil {
		c.serverError(w, err)
		return
	}
	s := w.(*sessionResponse).session
	if !ok || !p.Published && (s == nil || !s.Authenticated || c.publicationOwner(w) != p.Owner) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="dokument.pdf"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "dokument.pdf", time.Time{}, bytes.NewReader(p.Data))
}

func (c *Handler) ExamsFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	s := w.(*sessionResponse).session
	if s == nil || !s.Authenticated {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	object, err := c.exams.Open(r.Context(), s.UserID, r.PathValue("id"))
	if err != nil {
		c.downloadError(w, r, err, "Die Datei konnte nicht geladen werden. Versuche es später erneut.")
		return
	}
	defer object.Close()
	audit.Audit(r.Context(), "exam_document.access", "granted", s.UserID, slog.String("document_id", r.PathValue("id")))
	w.Header().Set("Content-Disposition", `inline; filename="altklausur.pdf"`)
	servePDF(w, r, object, "altklausur.pdf")
}

func servePDF(w http.ResponseWriter, r *http.Request, object *storage.Object, filename string) {
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if seeker, ok := object.ReadCloser.(io.ReadSeeker); ok {
		http.ServeContent(w, r, filename, time.Time{}, seeker)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(object.Info.Size, 10))
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.CopyN(w, object, object.Info.Size); err != nil {
		log.Printf("Download %s: %v", filename, err)
	}
}

func (c *Handler) CalendarCover(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	object, err := c.events.OpenCover(r.Context(), r.PathValue("event"))
	if err != nil {
		c.downloadError(w, r, err, "Das Titelbild konnte nicht geladen werden.")
		return
	}
	c.serveMediaObject(w, r, object)
}

func (c *Handler) MediaFile(w http.ResponseWriter, r *http.Request) { c.mediaImageFile(w, r, false) }
func (c *Handler) AlbumCover(w http.ResponseWriter, r *http.Request) { c.mediaImageFile(w, r, true) }

func (c *Handler) mediaImageFile(w http.ResponseWriter, r *http.Request, cover bool) {
	w.Header().Set("Cache-Control", "no-store")
	open := c.media.Open
	if cover {
		open = c.media.OpenCover
	}
	object, err := open(r.Context(), r.PathValue("id"), r.PathValue("size"))
	if err != nil {
		c.downloadError(w, r, err, "Das Bild konnte nicht geladen werden.")
		return
	}
	c.serveMediaObject(w, r, object)
}

func (c *Handler) serveMediaObject(w http.ResponseWriter, r *http.Request, object *storage.Object) {
	defer object.Close()
	seeker, ok := object.ReadCloser.(io.ReadSeeker)
	if !ok {
		file, err := os.CreateTemp("", "media")
		if err != nil {
			c.serverError(w, err)
			return
		}
		defer os.Remove(file.Name())
		defer file.Close()
		if written, err := io.Copy(file, io.LimitReader(object, object.Info.Size+1)); err != nil || written != object.Info.Size {
			http.Error(w, "Das Bild konnte nicht geladen werden.", http.StatusServiceUnavailable)
			return
		}
		seeker = file
	}
	w.Header().Set("Content-Type", object.Info.ContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300, must-revalidate")
	if object.Info.ETag != "" {
		w.Header().Set("ETag", object.Info.ETag)
	}
	http.ServeContent(w, r, "image", object.Info.Modified, seeker)
}
