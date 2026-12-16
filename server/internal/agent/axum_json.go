package agent

// Bodies of the sidecar's internal API that are read as axum's Json extractor read them, which is the contract the
// sidecar expects: a rejection is plain text, not a problem document, with the statuses 415 wrong content type, 400
// not JSON, 422 a body of the wrong shape, and the prefixes below; the message after the prefix is Go's.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/coollabsio/orbit/server/internal/httpx"
)

// axumRejection is a plain-text answer written in place of the handler's.
type axumRejection struct {
	status int
	text   string
}

// axumJSON reads the body into dst as axum's Json<T> with #[serde(deny_unknown_fields)]: a pointer field or one
// tagged `default:""` may be absent, every other field must be there. false: the rejection is written, and the
// handler returns nil.
func axumJSON(c *httpx.Ctx, dst any) bool { return axumDecode(c, dst, true) }

// axumJSONLoose is axumJSON for a body type without #[serde(deny_unknown_fields)]: unknown fields are ignored.
func axumJSONLoose(c *httpx.Ctx, dst any) bool { return axumDecode(c, dst, false) }

func axumDecode(c *httpx.Ctx, dst any, strict bool) bool {
	mediaType, _, err := mime.ParseMediaType(c.R.Header.Get("Content-Type"))
	if err != nil || !(mediaType == "application/json" ||
		strings.HasPrefix(mediaType, "application/") && strings.HasSuffix(mediaType, "+json")) {
		return writeRejection(c, &axumRejection{http.StatusUnsupportedMediaType,
			"Expected request with `Content-Type: application/json`"})
	}
	body, err := io.ReadAll(c.R.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return writeRejection(c, &axumRejection{http.StatusRequestEntityTooLarge,
				"Failed to buffer the request body: length limit exceeded"})
		}
		return writeRejection(c, &axumRejection{http.StatusBadRequest, "Failed to buffer the request body"})
	}
	if !json.Valid(body) {
		return writeRejection(c, &axumRejection{http.StatusBadRequest,
			"Failed to parse the request body as JSON: invalid JSON"})
	}
	shape := func(detail string) bool {
		return writeRejection(c, &axumRejection{http.StatusUnprocessableEntity,
			"Failed to deserialize the JSON body into the target type: " + detail})
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return shape("invalid type: expected a struct")
	}
	target := reflect.TypeOf(dst).Elem()
	for i := 0; i < target.NumField(); i++ {
		field := target.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		raw, present := fields[name]
		_, hasDefault := field.Tag.Lookup("default")
		optional := field.Type.Kind() == reflect.Pointer || hasDefault
		if !present && !optional {
			return shape("missing field `" + name + "`")
		}
		if present && !optional && string(bytes.TrimSpace(raw)) == "null" && field.Type != reflect.TypeOf(json.RawMessage{}) {
			return shape("invalid type: null, expected a value for `" + name + "`")
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if strict {
		decoder.DisallowUnknownFields()
	}
	if err := decoder.Decode(dst); err != nil {
		return shape(err.Error())
	}
	return true
}

// writeRejection writes the plain-text answer.
func writeRejection(c *httpx.Ctx, rejection *axumRejection) bool {
	httpx.PlainText(c.W, rejection.status, rejection.text)
	return false
}

func itoa(value int) string { return strconv.Itoa(value) }

// invalidBodyErr is ApiJson's 400 for a body that does not fit.
func invalidBodyErr() error {
	return httpx.NewError(http.StatusBadRequest, "invalid_request", "Invalid request", "The request body is not valid.")
}

// DecodeAxum is axumJSON for other packages (routines): false when the rejection is written.
func DecodeAxum(c *httpx.Ctx, dst any) bool { return axumJSON(c, dst) }

// DecodeAxumLoose is axumJSONLoose for other packages.
func DecodeAxumLoose(c *httpx.Ctx, dst any) bool { return axumJSONLoose(c, dst) }

// RejectShape writes axum's 422 for a body of the wrong shape; the handler returns nil.
func RejectShape(c *httpx.Ctx, detail string) error {
	writeRejection(c, &axumRejection{http.StatusUnprocessableEntity,
		"Failed to deserialize the JSON body into the target type: " + detail})
	return nil
}
