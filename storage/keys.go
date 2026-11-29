package storage

import (
	"crypto/rand"
	"fmt"
)

// NewObjectToken's randomness is independent of SQLite and its restore point.
func NewObjectToken() string { return rand.Text() }

func ValidObjectToken(value string) bool {
	if len(value) != 26 {
		return false
	}
	for _, char := range value {
		if !(char >= 'A' && char <= 'Z' || char >= '2' && char <= '7') {
			return false
		}
	}
	return true
}

func AlbumCoverPreviewKey(albumID string, size int) string {
	return fmt.Sprintf("events/%s/cover/p/%d.jpg", albumID, size)
}

func MediaSourceKey(mediaID string) string {
	return fmt.Sprintf("media/%s/source", mediaID)
}

func MediaPreviewKey(mediaID string, size int) string {
	return fmt.Sprintf("media/%s/p/%d.jpg", mediaID, size)
}

// ExamSourceKey retains existing exam object keys across URL and model renames.
func ExamSourceKey(documentID string) string {
	return fmt.Sprintf("archive/%s/source.pdf", documentID)
}
