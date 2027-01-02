package apperr

import (
	"errors"
	"net/http"
)

type Code string

const (
	NotFound               Code = "not_found"
	Conflict               Code = "conflict"
	Invalid                Code = "invalid_argument"
	Unauthenticated        Code = "unauthenticated"
	Forbidden              Code = "forbidden"
	TooLarge               Code = "payload_too_large"
	MethodNotAllowed       Code = "method_not_allowed"
	Unavailable            Code = "unavailable"
	BadGateway             Code = "bad_gateway"
	AccountLocked          Code = "account_locked"
	PasswordChangeRequired Code = "password_change_required"
	ChecksumMismatch       Code = "checksum_mismatch"
	RateLimited            Code = "rate_limited"
	Internal               Code = "internal"
)

type Reason string

const (
	VersionExists         Reason = "version_exists"
	VersionPurged         Reason = "version_purged"
	UploadInProgress      Reason = "upload_in_progress"
	PurgeInProgress       Reason = "purge_in_progress"
	RepositoryPassthrough Reason = "repository_passthrough"
	RepositoryReadOnly    Reason = "repository_read_only"
	NameNotAllowed        Reason = "name_not_allowed"
	ExistsUpstream        Reason = "exists_upstream"
	NamespaceTaken        Reason = "namespace_taken"
	InvalidCredentials    Reason = "invalid_credentials" //nolint:gosec
	SingleSignOnAccount   Reason = "single_sign_on_account"
	PasswordLoginOff      Reason = "password_login_off"
	ManagementNetworkOnly Reason = "management_network_only"
	PasswordIncorrect     Reason = "password_incorrect"
	PasswordUnchanged     Reason = "password_unchanged"
	PasswordTooShort      Reason = "password_too_short"
	TokenLifetime         Reason = "token_lifetime"
	InvalidVersion        Reason = "invalid_version"
	SnapshotUpload        Reason = "snapshot_upload"
)

type Error struct {
	Code    Code
	Message string
	Err     error
	Reason  Reason
	Details map[string]any
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *Error) Unwrap() error {
	return e.Err
}

func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

func Wrap(code Code, message string, err error) *Error {
	return &Error{Code: code, Message: message, Err: err}
}

func (e *Error) WithReason(reason Reason, details map[string]any) *Error {
	e.Reason = reason
	e.Details = details
	return e
}

func ReasonOf(err error) (Reason, map[string]any) {
	var e *Error
	if !errors.As(err, &e) || e.Code == Internal {
		return "", nil
	}
	return e.Reason, e.Details
}

func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return Internal
}

func Is(err error, code Code) bool {
	return err != nil && CodeOf(err) == code
}

func MessageOf(err error) string {
	var e *Error
	if errors.As(err, &e) && e.Code != Internal {
		return e.Message
	}
	return "internal error"
}

func HTTPStatus(code Code) int {
	switch code {
	case NotFound:
		return http.StatusNotFound
	case Conflict:
		return http.StatusConflict
	case Invalid, ChecksumMismatch:
		return http.StatusBadRequest
	case Unauthenticated:
		return http.StatusUnauthorized
	case Forbidden, PasswordChangeRequired:
		return http.StatusForbidden
	case TooLarge:
		return http.StatusRequestEntityTooLarge
	case MethodNotAllowed:
		return http.StatusMethodNotAllowed
	case Unavailable:
		return http.StatusServiceUnavailable
	case BadGateway:
		return http.StatusBadGateway
	case AccountLocked:
		return http.StatusLocked
	case RateLimited:
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}
