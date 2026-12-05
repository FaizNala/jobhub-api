package internal

import (
	"fmt"
	"net/http"
)

// ErrorCode represents standardized error codes
type ErrorCode string

const (
	// Auth errors
	ErrorCodeInvalidCredentials    ErrorCode = "invalid_credentials"
	ErrorCodeEmailNotFound         ErrorCode = "email_not_found"
	ErrorCodeInvalidOTP            ErrorCode = "invalid_otp"
	ErrorCodeOTPExpired            ErrorCode = "otp_expired"
	ErrorCodeTooManyAttempts       ErrorCode = "too_many_attempts"
	ErrorCodeMaxOTPRequestsExceeded ErrorCode = "max_otp_requests_exceeded"
	ErrorCodeTokenExpired          ErrorCode = "token_expired"
	ErrorCodeTokenInvalid          ErrorCode = "token_invalid"
	ErrorCodeTokenRevoked          ErrorCode = "token_revoked"
	ErrorCodeUnauthorized          ErrorCode = "unauthorized"

	// User errors
	ErrorCodeUserNotFound          ErrorCode = "user_not_found"
	ErrorCodeUserDeleted           ErrorCode = "user_deleted"
	ErrorCodeUserAlreadyExists     ErrorCode = "user_already_exists"

	// Validation errors
	ErrorCodeValidationFailed      ErrorCode = "validation_failed"
	ErrorCodeInvalidInput          ErrorCode = "invalid_input"
	ErrorCodeInvalidTimezone       ErrorCode = "invalid_timezone"

	// Job matching errors
	ErrorCodeJobNotFound           ErrorCode = "job_not_found"
	ErrorCodeMatchNotFound         ErrorCode = "match_not_found"
	ErrorCodeDeckQuotaExhausted    ErrorCode = "deck_quota_exhausted"
	ErrorCodeMatchAlreadyProcessed ErrorCode = "match_already_processed"
	ErrorCodeCannotUndo            ErrorCode = "cannot_undo"

	// Application errors
	ErrorCodeApplicationNotFound   ErrorCode = "application_not_found"
	ErrorCodeApplicationExists     ErrorCode = "application_exists"
	ErrorCodeInvalidStage          ErrorCode = "invalid_stage"

	// Resume errors
	ErrorCodeResumeNotFound        ErrorCode = "resume_not_found"
	ErrorCodeMasterExists          ErrorCode = "master_exists"
	ErrorCodeCannotDeleteMaster    ErrorCode = "cannot_delete_master"
	ErrorCodeInvalidResumeKind     ErrorCode = "invalid_resume_kind"

	// Credit errors
	ErrorCodeInsufficientCredit    ErrorCode = "insufficient_credit"
	ErrorCodeCreditAccountNotFound ErrorCode = "credit_account_not_found"

	// Generic errors
	ErrorCodeForbidden             ErrorCode = "forbidden"
	ErrorCodeNotFound              ErrorCode = "not_found"
	ErrorCodeConflict              ErrorCode = "conflict"
	ErrorCodeRateLimited           ErrorCode = "rate_limited"
	ErrorCodeInternalError         ErrorCode = "internal_error"
	ErrorCodeNotImplemented        ErrorCode = "not_implemented"
)

// APIError represents a structured API error
type APIError struct {
	Code    ErrorCode              `json:"code"`
	Message string                 `json:"message"`
	Details map[string]interface{} `json:"details,omitempty"`
	status  int
}

// NewAPIError creates a new API error
func NewAPIError(code ErrorCode, message string, status int) *APIError {
	return &APIError{
		Code:    code,
		Message: message,
		Details: make(map[string]interface{}),
		status:  status,
	}
}

// WithDetails adds details to error
func (e *APIError) WithDetails(key string, value interface{}) *APIError {
	e.Details[key] = value
	return e
}

// Status returns HTTP status code
func (e *APIError) Status() int {
	return e.status
}

// Error implements error interface
func (e *APIError) Error() string {
	return fmt.Sprintf("[%s] %s", e.Code, e.Message)
}

// Common errors
func ErrUnauthorized(reason string) *APIError {
	return NewAPIError(ErrorCodeUnauthorized, reason, http.StatusUnauthorized)
}

func ErrForbidden() *APIError {
	return NewAPIError(ErrorCodeForbidden, "You do not have permission to access this resource", http.StatusForbidden)
}

func ErrNotFound(resource string) *APIError {
	return NewAPIError(ErrorCodeNotFound, fmt.Sprintf("%s not found", resource), http.StatusNotFound)
}

func ErrConflict(message string) *APIError {
	return NewAPIError(ErrorCodeConflict, message, http.StatusConflict)
}

func ErrValidation(message string, details map[string]interface{}) *APIError {
	err := NewAPIError(ErrorCodeValidationFailed, message, http.StatusUnprocessableEntity)
	err.Details = details
	return err
}

func ErrInternalError(message string) *APIError {
	return NewAPIError(ErrorCodeInternalError, message, http.StatusInternalServerError)
}

func ErrRateLimited(retryAfter int) *APIError {
	err := NewAPIError(ErrorCodeRateLimited, "Too many requests", http.StatusTooManyRequests)
	err.WithDetails("retry_after", retryAfter)
	return err
}

func ErrNotImplemented() *APIError {
	return NewAPIError(ErrorCodeNotImplemented, "This feature is not yet implemented", http.StatusNotImplemented)
}
