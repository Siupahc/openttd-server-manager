package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// maxBodyBytes bounds JSON request bodies, unless an endpoint says otherwise.
const maxBodyBytes = 64 << 10

// decodeJSON reads the single JSON value of the request body into v. On failure
// it writes the error response and returns false. Neither the body nor the
// decoder's messages, which may quote it, are echoed or logged.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSONLimit(w, r, v, maxBodyBytes, false)
}

// decodeJSONLimit is decodeJSON for bodies of at most limit bytes. With
// useNumber, numbers decoded into an any are json.Number, which keeps integers
// exact.
func decodeJSONLimit(w http.ResponseWriter, r *http.Request, v any, limit int64, useNumber bool) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if useNumber {
		dec.UseNumber()
	}
	if err := dec.Decode(v); err != nil {
		writeDecodeError(w, err)
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeDecodeError(w, err)
		return false
	}
	return true
}

// writeDecodeError reports why a body was rejected. A nil err stands for a
// second value following the first one.
func writeDecodeError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	var wrongType *json.UnmarshalTypeError
	message := "request body is not valid JSON"
	switch {
	case errors.As(err, &tooLarge):
		WriteError(w, http.StatusRequestEntityTooLarge, CodeTooLarge, "request body is too large")
		return
	case err == nil:
		message = "request body must contain a single JSON value"
	case errors.Is(err, io.EOF):
		message = "request body is required"
	case errors.As(err, &wrongType) && wrongType.Field != "":
		message = "field " + wrongType.Field + " has the wrong type"
	case errors.As(err, &wrongType):
		message = "request body must be a JSON object"
	}
	WriteError(w, http.StatusBadRequest, CodeInvalidInput, message)
}
