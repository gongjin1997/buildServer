package build

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"swr.local/swr-builder/internal/config"
)

type DockerCommandError struct {
	Code, Command, Output string
	ExitCode              int
	cause                 error
}

func (e *DockerCommandError) Unwrap() error { return e.cause }
func (e *DockerCommandError) Error() string {
	switch e.Code {
	case "DOCKER_NOT_FOUND":
		return "找不到 Docker 命令，请检查构建机的 Docker CLI 配置"
	case "DOCKER_TIMEOUT":
		return "Docker " + e.Command + " 超时，请查看构建日志"
	case "DOCKER_CANCELLED":
		return "Docker " + e.Command + " 已取消"
	case "DOCKER_TLS":
		return "Docker " + e.Command + " 的仓库或认证服务 TLS/协议校验失败，请在构建机配置 /etc/docker/certs.d/<仓库域名>/ca.crt；若使用无 SAN 私有证书或 HTTP 仓库，请在 /etc/docker/daemon.json 的 insecure-registries 中加入仓库域名并重启 Docker（平台 API 设置不替代构建引擎配置）"
	default:
		return fmt.Sprintf("Docker %s 失败（退出码 %d），请查看构建日志", e.Command, e.ExitCode)
	}
}

// DockerRunner 统一登录、构建、检查和推送的输出、退出码、取消及脱敏。
// 任务日志保留完整命令输出；后台错误保留最后 32 KiB，避免只剩泛化提示。
type DockerRunner struct {
	Binary, Directory string
	Log               io.Writer
	Logger            *slog.Logger
	secrets           []string
}

func NewDockerRunner(binary, directory string, output io.Writer, logger *slog.Logger, registries ...config.RegistryConfig) *DockerRunner {
	if output == nil {
		output = io.Discard
	}
	r := &DockerRunner{Binary: binary, Directory: directory, Log: output, Logger: logger}
	for _, registry := range registries {
		if registry.Username == "" && registry.Password == "" {
			continue
		}
		for _, value := range []string{registry.Password, redactedUsername(registry.Username), base64.StdEncoding.EncodeToString([]byte(registry.Username + ":" + registry.Password))} {
			if value != "" {
				r.secrets = append(r.secrets, value, url.QueryEscape(value))
			}
		}
	}
	return r
}

const maxDockerJobLogBytes int64 = 32 << 20

type dockerOutput struct {
	mu                      sync.Mutex
	log                     io.Writer
	redact                  func(string) string
	cancel                  context.CancelFunc
	pending, tail, safeTail []byte
	written                 int64
	truncated               bool
}

type dockerStreamWriter struct {
	parent  *dockerOutput
	capture *[]byte
}

func (s *dockerStreamWriter) Write(p []byte) (int, error) {
	s.parent.mu.Lock()
	if s.capture != nil {
		*s.capture = appendDockerTail(*s.capture, p)
	}
	s.parent.mu.Unlock()
	return s.parent.Write(p)
}

func appendDockerTail(tail, p []byte) []byte {
	tail = append(tail, p...)
	if len(tail) > 32<<10 {
		tail = append([]byte(nil), tail[len(tail)-(32<<10):]...)
	}
	return tail
}

func (w *dockerOutput) emit(p []byte) error {
	safe := w.redact(string(p))
	w.safeTail = appendDockerTail(w.safeTail, []byte(safe))
	if w.written >= maxDockerJobLogBytes {
		if !w.truncated {
			w.truncated = true
			_, _ = io.WriteString(w.log, "\n[构建日志已达到 32 MiB 上限，后续输出已截断]\n")
		}
		return nil
	}
	n, err := io.WriteString(w.log, safe)
	w.written += int64(n)
	return err
}

func (w *dockerOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tail = appendDockerTail(w.tail, p)
	w.pending = append(w.pending, p...)
	for {
		end := bytes.IndexAny(w.pending, "\n\r")
		if end < 0 {
			break
		}
		lineEnd := end + 1
		if w.pending[end] == '\r' && lineEnd < len(w.pending) && w.pending[lineEnd] == '\n' {
			lineEnd++
		}
		if err := w.emit(w.pending[:lineEnd]); err != nil {
			w.cancel()
			return 0, err
		}
		rem := len(w.pending) - lineEnd
		if rem == 0 {
			w.pending = w.pending[:0]
		} else {
			copy(w.pending, w.pending[lineEnd:])
			w.pending = w.pending[:rem]
		}
	}
	if len(w.pending) > 1<<20 {
		w.cancel()
		return 0, fmt.Errorf("Docker 输出单行超过 1 MiB")
	}
	return len(p), nil
}

func (w *dockerOutput) flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) == 0 {
		return nil
	}
	err := w.emit(w.pending)
	w.pending = nil
	return err
}

func (r *DockerRunner) redact(value string) string {
	for _, secret := range r.secrets {
		value = strings.ReplaceAll(value, secret, "[REDACTED]")
	}
	return value
}

func (r *DockerRunner) Run(parent context.Context, configDir, stdin string, delegateToken bool, args ...string) (string, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	start := time.Now()
	command := strings.Join(args[:min(2, len(args))], " ")
	if len(args) > 0 && args[0] != "image" {
		command = args[0]
	}
	logger := r.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("command", command)
	logger.InfoContext(parent, "Docker 命令开始")
	fmt.Fprintf(r.Log, "\n==> Docker %s\n", command)
	cmd := exec.CommandContext(ctx, r.Binary, args...)
	cmd.Dir = r.Directory
	cmd.Env = append(os.Environ(), "DOCKER_CONFIG="+configDir)
	if len(args) > 0 && args[0] == "build" && os.Getenv("BUILDKIT_PROGRESS") == "" {
		cmd.Env = append(cmd.Env, "BUILDKIT_PROGRESS=plain")
	}
	if delegateToken {
		cmd.Env = append(cmd.Env, "BUILDKIT_NO_CLIENT_TOKEN=1")
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 5 * time.Second
	output := &dockerOutput{log: r.Log, redact: r.redact, cancel: cancel}
	var stdoutTail []byte
	cmd.Stdout = &dockerStreamWriter{parent: output, capture: &stdoutTail}
	cmd.Stderr = output
	exitCode := -1
	err := errors.Join(cmd.Run(), output.flush())
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	rawTail := string(output.tail)
	tail := string(output.safeTail)
	if err == nil {
		logger.InfoContext(parent, "Docker 命令完成", "exit_code", exitCode, "duration_ms", time.Since(start).Milliseconds())
		if len(stdoutTail) > 0 {
			return string(stdoutTail), nil
		}
		return rawTail, nil
	}
	code := "DOCKER_COMMAND_FAILED"
	lowerTail := strings.ToLower(rawTail)
	switch {
	case errors.Is(parent.Err(), context.DeadlineExceeded):
		code = "DOCKER_TIMEOUT"
		err = errors.Join(err, parent.Err())
	case errors.Is(parent.Err(), context.Canceled):
		code = "DOCKER_CANCELLED"
		err = errors.Join(err, parent.Err())
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, os.ErrNotExist):
		code = "DOCKER_NOT_FOUND"
	case strings.Contains(lowerTail, "x509:"),
		strings.Contains(lowerTail, "tls: failed to verify certificate"),
		strings.Contains(lowerTail, "http: server gave http response to https client"):
		code = "DOCKER_TLS"
	}
	problem := &DockerCommandError{Code: code, Command: command, ExitCode: exitCode, Output: tail, cause: err}
	logger.ErrorContext(parent, "Docker 命令失败", "code", code, "exit_code", exitCode,
		"duration_ms", time.Since(start).Milliseconds(), "error_type", fmt.Sprintf("%T", err), "error", r.redact(err.Error()), "output_tail", tail)
	return tail, problem
}

func DockerLastLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
