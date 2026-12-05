package internal

import (
	"go.laravel.com/web"
)

// Response format untuk semua API response
type Response struct {
	Data interface{} `json:"data,omitempty"`
	Error *ErrorDetail `json:"error,omitempty"`
	Meta *Metadata `json:"meta,omitempty"`
}

type ErrorDetail struct {
	Code    string                 `json:"code"`
	Message string                 `json:"message"`
	Details map[string]interface{} `json:"details,omitempty"`
}

type Metadata struct {
	RequestID string `json:"request_id"`
	Timestamp string `json:"timestamp"`
}

// PaginationMeta untuk cursor pagination
type PaginationMeta struct {
	Limit      int    `json:"limit"`
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
}

// ListResponse untuk daftar dengan pagination
type ListResponse struct {
	Data   interface{}   `json:"data"`
	Pagination PaginationMeta `json:"pagination"`
}

// Success returns success response with data
func Success(data interface{}) *web.Response {
	return web.JSON(Response{
		Data: data,
	})
}

// SuccessCreated returns 201 response
func SuccessCreated(data interface{}) *web.Response {
	resp := web.JSON(Response{
		Data: data,
	})
	return resp
}

// SuccessAccepted returns 202 response
func SuccessAccepted(data interface{}) *web.Response {
	resp := web.JSON(Response{
		Data: data,
	})
	return resp
}

// SuccessNoContent returns 204 No Content
func SuccessNoContent() *web.Response {
	return web.JSON(nil)
}

// Error returns error response
func Error(apiErr *APIError) *web.Response {
	resp := Response{
		Error: &ErrorDetail{
			Code:    string(apiErr.Code),
			Message: apiErr.Message,
		},
	}
	if len(apiErr.Details) > 0 {
		resp.Error.Details = apiErr.Details
	}
	return web.JSON(resp)
}

// List returns list response with pagination
func List(data interface{}, limit int, nextCursor string, hasMore bool) *web.Response {
	return web.JSON(ListResponse{
		Data: data,
		Pagination: PaginationMeta{
			Limit:      limit,
			NextCursor: nextCursor,
			HasMore:    hasMore,
		},
	})
}
