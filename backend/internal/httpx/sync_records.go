package httpx

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/timkrebs/ryft/internal/model"
)

// SyncRecordLimitError reports an oversized samples, sleep, workouts, or deleted array.
type SyncRecordLimitError struct {
	Field string
	Limit int
}

func (e *SyncRecordLimitError) Error() string {
	return fmt.Sprintf("%s: at most %d entries per request", e.Field, e.Limit)
}

func decodeSyncJSON(body io.Reader, v any) error {
	req, _ := v.(*model.SyncRequest)
	var first byte
	if req != nil {
		r := bufio.NewReader(body)
		var err error
		first, err = peekSyncJSONByte(r)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		body = r
	}
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if first != '{' {
		return dec.Decode(v)
	}
	err := decodeSyncObject(dec, req)
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// peekSyncJSONByte skips full buffers of leading whitespace so the look-ahead
// stays bounded, leaving the first non-space byte for the decoder.
func peekSyncJSONByte(r *bufio.Reader) (byte, error) {
	for {
		if _, err := r.Peek(1); err != nil {
			return 0, err
		}
		buf, _ := r.Peek(r.Buffered())
		for _, c := range buf {
			switch c {
			case ' ', '\t', '\r', '\n':
			default:
				return c, nil
			}
		}
		if _, err := r.Discard(len(buf)); err != nil {
			return 0, err
		}
	}
}

type syncJSONField struct {
	name  string
	index int
}

// SyncRequest is a flat struct. Keep declaration order for folded matches.
var syncJSONFields = func() []syncJSONField {
	t := reflect.TypeFor[model.SyncRequest]()
	fields := make([]syncJSONField, 0, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if !f.IsExported() || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		fields = append(fields, syncJSONField{name: name, index: i})
	}
	return fields
}()

func findSyncJSONField(key string) *syncJSONField {
	var folded *syncJSONField
	for i := range syncJSONFields {
		field := &syncJSONFields[i]
		if key == field.name {
			return field
		}
		if folded == nil && strings.EqualFold(key, field.name) {
			folded = field
		}
	}
	return folded
}

// decodeSyncObject walks one object with the strict decoder. Token syntax
// errors may be worded differently, and record type errors may name a shorter
// Go struct field path. Both still answer 400.
func decodeSyncObject(dec *json.Decoder, req *model.SyncRequest) error {
	if _, err := dec.Token(); err != nil {
		return err
	}
	dst := reflect.ValueOf(req).Elem()
	seen := make(map[string]bool, len(syncJSONFields))
	var firstLimit *SyncRecordLimitError
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		key := tok.(string)
		field := findSyncJSONField(key)
		if field == nil {
			return fmt.Errorf("json: unknown field %q", key)
		}
		if seen[field.name] {
			return fmt.Errorf("json: duplicate field %q", field.name)
		}
		seen[field.name] = true
		switch field.name {
		case "samples":
			err = decodeSyncRecords(dec, &req.Samples, field.name, model.MaxSamples)
		case "sleep":
			err = decodeSyncRecords(dec, &req.Sleep, field.name, model.MaxSleep)
		case "workouts":
			err = decodeSyncRecords(dec, &req.Workouts, field.name, model.MaxWorkouts)
		case "deleted":
			err = decodeSyncRecords(dec, &req.Deleted, field.name, model.MaxDeleted)
		default:
			err = dec.Decode(dst.Field(field.index).Addr().Interface())
		}
		if err == nil {
			continue
		}
		var over *SyncRecordLimitError
		if !errors.As(err, &over) {
			return err
		}
		if firstLimit == nil {
			firstLimit = over
		}
		// Finish the array so the remaining keys can be checked for duplicates.
		if err := discardSyncRecords(dec); err != nil {
			var syntax *json.SyntaxError
			if errors.As(err, &syntax) {
				// A dangling comma immediately after the record limit still
				// answers 422: More saw the comma before reading the next value.
				return firstLimit
			}
			return err
		}
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	if firstLimit != nil {
		return firstLimit
	}
	return nil
}

// discardedSyncRecord lets the decoder check one JSON value's syntax without
// allocating its fields or retaining the bytes.
type discardedSyncRecord struct{}

func (*discardedSyncRecord) UnmarshalJSON([]byte) error { return nil }

func discardSyncRecords(dec *json.Decoder) error {
	var discard discardedSyncRecord
	for dec.More() {
		if err := dec.Decode(&discard); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func decodeSyncRecords[T any](dec *json.Decoder, dst *[]T, field string, limit int) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch tok {
	case nil:
		*dst = nil
		return nil
	case json.Delim('['):
	default:
		value := "number"
		switch tok.(type) {
		case json.Delim:
			value = "object"
		case string:
			value = "string"
		case bool:
			value = "bool"
		}
		return &json.UnmarshalTypeError{
			Value: value, Type: reflect.TypeFor[[]T](), Offset: dec.InputOffset(),
			Struct: "SyncRequest", Field: field,
		}
	}

	records := []T{}
	var elem, zero T
	for dec.More() {
		if len(records) == limit {
			return &SyncRecordLimitError{Field: field, Limit: limit}
		}
		elem = zero
		if err := dec.Decode(&elem); err != nil {
			return err
		}
		records = append(records, elem)
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	*dst = records
	return nil
}
