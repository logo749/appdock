// Package testutil 提供集成测试夹具：真实 PostgREST 子进程（离线二进制）。
package testutil

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// PostgRESTBin 定位离线 PostgREST 二进制：env APPDOCK_POSTGREST_BIN 优先，
// 否则从当前目录向上查找 offline/postgrest（仓库根）。找不到返回空串。
func PostgRESTBin() string {
	if p := os.Getenv("APPDOCK_POSTGREST_BIN"); p != "" {
		return p
	}
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for i := 0; i < 6; i++ {
		p := filepath.Join(dir, "offline", "postgrest")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		dir = filepath.Dir(dir)
	}
	return ""
}

// StartPostgREST 以 authenticator 角色启动真实 PostgREST（db-pre-config 动态暴露），
// 返回基址；进程随测试清理。二进制缺失时 skip。
func StartPostgREST(t *testing.T, adminDSN, jwtSecret string) string {
	t.Helper()
	bin := PostgRESTBin()
	if bin == "" {
		t.Skip("offline/postgrest 二进制不存在，跳过 PostgREST 集成测试")
	}
	u, err := url.Parse(adminDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.User("authenticator") // 测试 pg_hba 为 trust；生产密码由 install.sh 设置

	// 选空闲端口
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	conf := fmt.Sprintf(`db-uri = "%s"
db-schemas = "platform_empty"
db-pre-config = "platform.postgrest_pre_config"
jwt-secret = "%s"
server-host = "127.0.0.1"
server-port = %d
`, u.String(), jwtSecret, port)
	confPath := filepath.Join(t.TempDir(), "postgrest.conf")
	if err := os.WriteFile(confPath, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, confPath)
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动 PostgREST 失败: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/")
		if err == nil {
			resp.Body.Close()
			return base
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("PostgREST 10s 内未就绪")
	return ""
}
