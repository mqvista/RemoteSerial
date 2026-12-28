package web

import (
	"encoding/json"
	"errors"
	"net/http"

	"rsagent/internal/i18n"
	"rsagent/internal/msg"
)

// errorBody 是接口的错误。显示的一端按 code 与 args 生成文字（R-009）；error 是同样内容的现成文字，
// 供还没有换到 locales/ 的 LuCI 使用。
type errorBody struct {
	Error string `json:"error"`
	msg.Payload
	Login bool `json:"login,omitempty"` // 需要先登录
}

// bodyOf 把错误转成接口的错误。没有对应消息的错误只有原始报错。
func bodyOf(err error) errorBody {
	return errorBody{Error: i18n.Say(err), Payload: msg.PayloadOf(err)}
}

// httpError 是指定了状态码的错误。
type httpError struct {
	code int
	err  error
}

func (e httpError) Error() string { return e.err.Error() }
func (e httpError) Unwrap() error { return e.err }

func writeErr(w http.ResponseWriter, status int, err error) { writeJSON(w, status, bodyOf(err)) }

// fail 返回一个错误，状态码由错误的种类决定。
func fail(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	var he httpError
	var m msg.Msg
	switch {
	case errors.As(err, &he):
		writeErr(w, he.code, he.err)
		return
	case errors.Is(err, msg.AccessUnavailable()), errors.Is(err, msg.RemoteUnavailable()), errors.Is(err, msg.ForwardUnavailable()), errors.Is(err, msg.UsbUnavailable()):
		status = http.StatusServiceUnavailable
	case errors.Is(err, msg.AccessGrantNotFound()), errors.Is(err, msg.AccessPendingExpired()), errors.Is(err, msg.RemoteNotFound()), errors.Is(err, msg.ForwardNotFound()), errors.Is(err, msg.UsbNotFound()), errors.Is(err, msg.ChannelUnknown()):
		status = http.StatusNotFound
	case errors.Is(err, msg.AccessCutsSelf()):
		status = http.StatusForbidden
	case errors.Is(err, msg.ConfigSaveFailed()):
	case errors.As(err, &m):
		status = http.StatusBadRequest
	}
	writeErr(w, status, err)
}

// decode 读出 JSON 请求体。
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		return msg.RequestInvalid().With(err)
	}
	return nil
}
