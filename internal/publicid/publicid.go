package publicid

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/fachschaftinformatik/web/internal/publicid/registry"
)

//go:generate go -C ../../tools tool sqlc generate -f ../internal/publicid/sqlc.yaml

type Querier = registry.DBTX

var ErrRetired = errors.New("public ID record has been retired")

var ErrIntegerExhausted = errors.New("public ID integer sequence exhausted")

func NextInteger(ctx context.Context, tx *sql.Tx, namespace string) (int64, error) {
	q := registry.New(tx)
	id, err := q.ReserveInteger(ctx, namespace)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	_, err = q.LastInteger(ctx, namespace)
	if err != nil {
		return 0, err
	}
	return 0, ErrIntegerExhausted
}

func New() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(fmt.Errorf("generate public ID: %w", err))
	}
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func Valid(value string) bool {
	if len(value) != 11 {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(raw) == 8 && base64.RawURLEncoding.EncodeToString(raw) == value
}

func Ensure(ctx context.Context, db Querier, namespace, recordID string) (string, error) {
	return ensure(ctx, db, namespace, recordID, New)
}

func ensure(ctx context.Context, db Querier, namespace, recordID string, generate func() string) (string, error) {
	if namespace == "" || recordID == "" {
		return "", errors.New("public ID namespace and record ID must not be empty")
	}
	q := registry.New(db)
	for range 32 {
		reservation, err := q.FindReservation(ctx, registry.FindReservationParams{Namespace: namespace, RecordID: recordID})
		if err == nil {
			if reservation.Retired != 0 {
				return "", ErrRetired
			}
			return reservation.PublicID, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		value := generate()
		n, err := q.InsertReservation(ctx, registry.InsertReservationParams{Namespace: namespace, RecordID: recordID, PublicID: value})
		if err != nil {
			return "", err
		}
		if n == 1 {
			return value, nil
		}
	}
	return "", errors.New("public ID allocation exhausted collision retries")
}

func Resolve(ctx context.Context, db Querier, namespace, value string) (string, error) {
	if !Valid(value) {
		return "", sql.ErrNoRows
	}
	return registry.New(db).ResolveReference(ctx, registry.ResolveReferenceParams{Namespace: namespace, PublicID: value})
}

func Lookup(ctx context.Context, db Querier, namespace, recordID string) (string, error) {
	return registry.New(db).LookupReference(ctx, registry.LookupReferenceParams{Namespace: namespace, RecordID: recordID})
}
