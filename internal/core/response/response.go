// Package response wraps Fiber JSON responses behind named helpers so handlers never inline a status code,
// and the error envelope `{"error": msg}` stays the same across the API.
//
// A refusal returns ErrWritten, never nil, so a helper that answered the request stops its caller whatever the caller
// tests: `if resp != nil`, `if err != nil`. The server's error handler ignores it.
package response

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
)

// ErrWritten is what a refusal returns: the answer is written, the request is over.
var ErrWritten = errors.New("response written")

// refuse writes an error answer and returns ErrWritten.
func refuse(c fiber.Ctx, code int, body fiber.Map) error {
	if err := c.Status(code).JSON(body); err != nil {
		return err
	}

	return ErrWritten
}

// Success writes 200 with data as the body.
func Success(c fiber.Ctx, data any) error {
	return c.Status(fiber.StatusOK).JSON(data)
}

// Created writes 201 with data as the body.
func Created(c fiber.Ctx, data any) error {
	return c.Status(fiber.StatusCreated).JSON(data)
}

// NoContent writes 204 and no body.
func NoContent(c fiber.Ctx) error {
	return c.SendStatus(fiber.StatusNoContent)
}

// BadRequest writes 400 with msg.
func BadRequest(c fiber.Ctx, msg string) error {
	return refuse(c, fiber.StatusBadRequest, fiber.Map{"error": msg})
}

// BadRequestFields is BadRequest plus the list of refused fields.
func BadRequestFields(c fiber.Ctx, summary string, fields any) error {
	return refuse(c, fiber.StatusBadRequest, fiber.Map{"error": summary, "fields": fields})
}

// ConflictCode writes 409 with msg and a code a client branches on, which the message is not for.
func ConflictCode(c fiber.Ctx, code, msg string) error {
	return refuse(c, fiber.StatusConflict, fiber.Map{"error": msg, "code": code})
}

// Unauthorized writes 401, the caller is not identified.
func Unauthorized(c fiber.Ctx, msg string) error {
	return refuse(c, fiber.StatusUnauthorized, fiber.Map{"error": msg})
}

// Forbidden writes 403, the caller is identified and still may not.
func Forbidden(c fiber.Ctx, msg string) error {
	return refuse(c, fiber.StatusForbidden, fiber.Map{"error": msg})
}

// NotFound writes 404.
func NotFound(c fiber.Ctx, msg string) error {
	return refuse(c, fiber.StatusNotFound, fiber.Map{"error": msg})
}

// Conflict writes 409, a state the operator can fix and retry.
func Conflict(c fiber.Ctx, msg string) error {
	return refuse(c, fiber.StatusConflict, fiber.Map{"error": msg})
}

// Unavailable writes 503, a temporary refusal.
func Unavailable(c fiber.Ctx, msg string) error {
	return refuse(c, fiber.StatusServiceUnavailable, fiber.Map{"error": msg})
}

// Accepted writes 202 with data as the body: the change waits for something, data says what.
func Accepted(c fiber.Ctx, data any) error {
	return c.Status(fiber.StatusAccepted).JSON(data)
}

// SignatureRequired refuses a change made without the signature the server asks for, 428 with what to sign in
// "signing", so a client can sign it and ask again.
func SignatureRequired(c fiber.Ctx, msg string, need any) error {
	return refuse(c, fiber.StatusPreconditionRequired, fiber.Map{"error": msg, "signing": need})
}

// Coded answers with an explicit status, for the app-wide error handler that repeats the status Fiber chose.
// Everything else uses a helper.
func Coded(c fiber.Ctx, code int, msg string) error {
	return refuse(c, code, fiber.Map{"error": msg})
}

// storeRefusal is the answer to a store error that has a better one than a 500: an id that is not a uuid is a 404,
// a row something still refers to and a duplicate key are a 409. A zero code is any other error. Decided here so it
// holds for every handler.
func storeRefusal(err error) (code int, msg, logged string) {
	switch {
	case err == nil:
	case database.MalformedID(err):
		return fiber.StatusNotFound, "not found", "request carried an id that is not a uuid"
	case database.InUse(err):
		return fiber.StatusConflict, "it is still in use, remove what refers to it first", "write refused by a reference"
	case database.UniqueViolation(err, ""):
		return fiber.StatusConflict, "a resource with the same unique value already exists", "write refused by a unique key"
	}

	return 0, "", ""
}

// Status is the status Internal answers err with.
func Status(err error) int {
	if code, _, _ := storeRefusal(err); code != 0 {
		return code
	}

	return fiber.StatusInternalServerError
}

// Internal logs err and answers a generic 500, except for the store errors with a better answer, see storeRefusal.
func Internal(c fiber.Ctx, err error) error {
	// Something below already answered.
	if errors.Is(err, ErrWritten) {
		return err
	}

	if code, msg, logged := storeRefusal(err); code != 0 {
		slog.Warn(logged, "err", err, "path", c.Path(), "method", c.Method())

		return refuse(c, code, fiber.Map{"error": msg})
	}

	if err != nil {
		slog.Error("handler internal error", "err", err, "path", c.Path(), "method", c.Method())
	}

	return refuse(c, fiber.StatusInternalServerError, fiber.Map{"error": "internal server error"})
}

// marshalOptions is the wire policy: a nil slice is [], a nil map stays null, invalid UTF-8
// is coerced rather than failing the response.
var marshalOptions = json.JoinOptions(
	json.FormatNilMapAsNull(true),
	jsontext.AllowInvalidUTF8(true),
	jsonnum.Options,
)

// Marshal renders v under the wire policy. The server wires it as the app's JSON encoder.
func Marshal(v any) ([]byte, error) {
	return json.Marshal(v, marshalOptions)
}

// Unmarshal parses request JSON under json/v2 defaults, which refuse a duplicate member
// or a mistyped value instead of absorbing it.
func Unmarshal(data []byte, v any) error {
	return json.Unmarshal(data, v, jsonnum.Options)
}

// Head answers a HEAD with the length a GET would send and no body. SendStatus would write the status text as the
// body and set its length.
func Head(c fiber.Ctx, size int64) error {
	c.Response().SkipBody = true
	c.Response().Header.SetContentLength(int(size))

	return nil
}

// Empty writes status with no body, where SendStatus would write the status text.
func Empty(c fiber.Ctx, status int) error {
	c.Status(status)
	c.Response().ResetBody()

	return nil
}

// CacheControl lets shared caches keep a public repository's files. One that never changes is kept a day, one that
// changes is asked for again every time.
func CacheControl(public, immutable bool) string {
	if immutable {
		return cacheScope(public) + ", max-age=86400"
	}

	return cacheScope(public) + ", no-cache"
}

// CacheByDigest lets caches keep a file named by its digest for a year, the name being its content.
func CacheByDigest(public bool) string {
	return cacheScope(public) + ", max-age=31536000, immutable"
}

func cacheScope(public bool) string {
	if public {
		return "public"
	}

	return "private"
}

// Body is the request body as a reader: the stream a large upload arrives as, or the bytes of a small one.
func Body(c fiber.Ctx) io.Reader {
	if c.Request().IsBodyStream() {
		return c.Request().BodyStream()
	}

	return bytes.NewReader(c.Body())
}
