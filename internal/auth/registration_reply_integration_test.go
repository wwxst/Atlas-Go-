package auth

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

const ordinaryRegistrationPath = "/api/user/auth/register"

// discardedReply 只供测试进程观察 Handler 的结果，不将响应头或正文写给客户端。
// 注册凭据可能存在于记录的正文；测试不得把该正文写进日志。
type discardedReply struct {
	recorded *httptest.ResponseRecorder
	closeErr error
}

// postWithoutReply 用环回 TCP 调用真实 Handler。等它返回后再关连接，
// 将“成功响应未送达”和“请求尚未完成就被取消”区分开。
func postWithoutReply(ctx context.Context, handler http.Handler, body []byte) (*httptest.ResponseRecorder, error) {
	results := make(chan discardedReply, 1)
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != ordinaryRegistrationPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if requests.Add(1) != 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		recorded := httptest.NewRecorder()
		handler.ServeHTTP(recorded, r)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			err = conn.Close()
		}
		results <- discardedReply{recorded: recorded, closeErr: err}
	}))
	// 让客户端与 Handler 共用实验期限；即使 Handler 尚未读取请求体，也能感知取消。
	server.Config.BaseContext = func(net.Listener) context.Context { return ctx }
	server.Start()
	defer server.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+ordinaryRegistrationPath, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("无法创建环回注册请求")
	}
	req.Header.Set("Content-Type", "application/json")
	response, clientErr := server.Client().Do(req)
	if response != nil {
		_ = response.Body.Close()
	}
	if response != nil || !errors.Is(clientErr, io.EOF) || ctx.Err() != nil {
		return nil, errors.New("客户端未观察到无响应的 EOF")
	}
	select {
	case reply := <-results:
		if reply.closeErr != nil || requests.Load() != 1 {
			return nil, errors.New("没有确认单次请求完成后的断连")
		}
		return reply.recorded, nil
	case <-ctx.Done():
		return nil, errors.New("未取得断连前的服务端结果")
	}
}

// TestPostWithoutReply 只验证 TCP 夹具。真实注册、持久化与恢复由独占依赖子用例验证。
func TestPostWithoutReply(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	recorded, err := postWithoutReply(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, readErr := io.ReadAll(r.Body)
		if readErr != nil || r.Method != http.MethodPost || r.URL.Path != ordinaryRegistrationPath || string(got) != `{"fixture":true}` {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("fixture-committed"))
	}), []byte(`{"fixture":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if recorded.Code != http.StatusCreated || recorded.Body.String() != "fixture-committed" {
		t.Fatal("断连夹具没有保留 Handler 的真实结果")
	}
}

func TestPostWithoutReplyCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	observed := make(chan bool, 1)
	recorded, err := postWithoutReply(ctx, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// 不读请求体，验证服务端取消不是依赖 TCP 读到对端关闭。
		cancel()
		select {
		case <-r.Context().Done():
			observed <- true
		case <-time.After(time.Second):
			observed <- false
		}
	}), []byte(`{"fixture":true}`))
	if recorded != nil || err == nil {
		t.Fatal("被取消的请求不能被计为成功响应丢失")
	}
	select {
	case canceled := <-observed:
		if !canceled {
			t.Fatal("Handler 未收到实验取消")
		}
	default:
		t.Fatal("实验没有执行 Handler")
	}
}

// newRegistrationObserver 先占住单独的物理连接，后续观察不借用处理 HTTP 请求的事务。
func newRegistrationObserver(t *testing.T, ctx context.Context, db *sql.DB, target string) func() (count, id int64) {
	t.Helper()
	observer, err := db.Conn(ctx)
	if err != nil {
		t.Fatal("无法取得独立的注册观测连接")
	}
	t.Cleanup(func() {
		if err := observer.Close(); err != nil {
			t.Error("关闭注册观测连接失败")
		}
	})
	return func() (count, id int64) {
		t.Helper()
		const query = `SELECT count(*), COALESCE(max(id), 0) FROM public.user_account WHERE email = $1`
		if err := observer.QueryRowContext(ctx, query, target).Scan(&count, &id); err != nil {
			t.Fatal("读取独立连接上的注册结果失败")
		}
		return count, id
	}
}

// checkRegistrationReplyLost 核对账号已提交时的恢复入口。密码可选，因此需要分别验证密码和新登录验证码。
func checkRegistrationReplyLost(t *testing.T, ctx context.Context, db *sql.DB, router *gin.Engine,
	messages <-chan fixtureMail, target, password string,
) {
	t.Helper()
	const prefix = "/api/user/auth"
	call := newUserAuthCaller(t, ctx, router)
	account := newRegistrationObserver(t, ctx, db, target)
	if count, _ := account(); count != 0 {
		t.Fatal("响应丢失实验的合成目标不是新账号")
	}
	code := readUserAuthCode(t, ctx, call, messages, "REGISTER", target, "")
	register := map[string]string{"target": target, "targetType": email, "code": code}
	if password != "" {
		register["password"] = password
	}
	request, err := json.Marshal(register)
	if err != nil {
		t.Fatal("编码合成注册请求失败")
	}
	recorded, err := postWithoutReply(ctx, router, request)
	if err != nil {
		t.Fatal(err)
	}
	var dropped struct {
		Code int
		Msg  json.RawMessage
		Data TokenPair
	}
	if err := json.Unmarshal(recorded.Body.Bytes(), &dropped); err != nil || recorded.Code != http.StatusOK ||
		dropped.Code != 200 || !bytes.Equal(dropped.Msg, []byte("null")) ||
		dropped.Data.AccessToken == "" || dropped.Data.RefreshToken == "" {
		t.Fatal("HTTP 断连前 Handler 未形成成功注册响应")
	}
	count, committedID := account()
	if count != 1 || committedID <= 0 {
		t.Fatal("客户端收到 EOF 后，独立连接未观察到唯一已提交账号")
	}
	call(http.MethodPost, ordinaryRegistrationPath, "", register, 400, 40015)

	// 恢复不能取用丢失响应中的 Token，也不能重用注册验证码充当登录验证码。
	login := map[string]string{"target": target, "targetType": email}
	if password != "" {
		login["password"] = password
	} else {
		login["code"] = readUserAuthCode(t, ctx, call, messages, "LOGIN", target, "")
	}
	var pair TokenPair
	data := call(http.MethodPost, prefix+"/login", "", login, 200, 200)
	if err := json.Unmarshal(data, &pair); err != nil || pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatal("响应丢失后的正常登录未返回双 Token")
	}
	var me struct{ ID, Email string }
	data = call(http.MethodGet, "/api/user/me", pair.AccessToken, nil, 200, 200)
	if err := json.Unmarshal(data, &me); err != nil || me.Email != target || me.ID != strconv.FormatInt(committedID, 10) {
		t.Fatal("恢复登录未指向原来已提交的账号")
	}
	if count, id := account(); count != 1 || id != committedID {
		t.Fatal("丢失响应后的重试改变了账号数量或身份")
	}
	call(http.MethodPost, prefix+"/logout", pair.AccessToken, nil, 200, 200)
}
