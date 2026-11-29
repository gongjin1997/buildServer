package build

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/config"
)

func dockerFixture(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDockerRunnerPreservesExitAndSanitizesLogs(t *testing.T) {
	var jobLog, backend bytes.Buffer
	binary := dockerFixture(t, "read -r auth_line\nprintf 'build account fixture-user: %s\\n' \"$auth_line\"\nprintf 'x509: certificate signed by unknown authority\\n' >&2\nexit 17\n")
	runner := NewDockerRunner(binary, t.TempDir(), &jobLog, slog.New(slog.NewJSONHandler(&backend, nil)), config.RegistryConfig{Username: "fixture-user", Password: "fixture-password"})
	_, err := runner.Run(t.Context(), t.TempDir(), "fixture-password\n", false, "login")
	var problem *DockerCommandError
	if !errors.As(err, &problem) || problem.ExitCode != 17 || problem.Code != "DOCKER_TLS" {
		t.Fatal(err)
	}
	for _, output := range []string{jobLog.String(), backend.String(), problem.Output, problem.Error()} {
		if strings.Contains(output, "fixture-user") || strings.Contains(output, "fixture-password") {
			t.Fatal("credential leaked")
		}
	}
	if !strings.Contains(backend.String(), "unknown authority") || !strings.Contains(backend.String(), `"exit_code":17`) || !strings.Contains(jobLog.String(), "unknown authority") {
		t.Fatal("lost command diagnostic")
	}
}

func TestDockerRunnerKeepsMachineOutputSeparateFromRedactedLog(t *testing.T) {
	var jobLog bytes.Buffer
	runner := NewDockerRunner(dockerFixture(t, "printf 'linux/arm64 cn-north-4@AKIDFIXTURE1234\\n'\n"), t.TempDir(), &jobLog, nil,
		config.RegistryConfig{Username: "arm64", Password: "fixture-password"}, config.RegistryConfig{Username: "cn-north-4@AKIDFIXTURE1234", Password: "other-password"})
	output, err := runner.Run(t.Context(), t.TempDir(), "", false, "image", "inspect")
	if err != nil || !strings.HasPrefix(DockerLastLine(output), "linux/arm64") {
		t.Fatal("redaction must not corrupt architecture/digest checks", err)
	}
	// A short robot name is an ordinary word; only the access key part of an SWR username is hidden.
	if !strings.Contains(jobLog.String(), "linux/arm64") || strings.Contains(jobLog.String(), "AKIDFIXTURE1234") || !strings.Contains(jobLog.String(), "cn-north-4@") {
		t.Fatalf("job log redaction: %q", jobLog.String())
	}
}

func TestDockerOutputRedactsAcrossChunksBeforeTruncatingTail(t *testing.T) {
	var jobLog bytes.Buffer
	runner := NewDockerRunner("docker", "", &jobLog, nil, config.RegistryConfig{Password: "private-secret-LEAK"})
	writer := &dockerOutput{log: &jobLog, redact: runner.redact, cancel: func() {}}
	for _, part := range []string{"private-secret-", "LEAK" + strings.Repeat("a", (32<<10)-5) + "\n"} {
		if _, err := writer.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.flush(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(writer.tail), "LEAK") || strings.Contains(string(writer.safeTail), "LEAK") || strings.Contains(jobLog.String(), "LEAK") {
		t.Fatal("tail boundary leaked a partial secret")
	}
}

func TestDockerRunnerCancelsChildProcessGroup(t *testing.T) {
	var output bytes.Buffer
	runner := NewDockerRunner(dockerFixture(t, "sleep 30 &\nworker_child=$!\nprintf '%s\\n' \"$worker_child\"\nwait\n"), t.TempDir(), &output, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	tail, err := runner.Run(ctx, t.TempDir(), "", false, "build")
	var problem *DockerCommandError
	if !errors.As(err, &problem) || problem.Code != "DOCKER_TIMEOUT" || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(tail))
	if err != nil || pid <= 0 {
		t.Fatal("child process did not start", err)
	}
	deadline := time.Now().Add(300 * time.Millisecond)
	for {
		stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
		if err != nil || strings.Fields(string(stat))[2] == "Z" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cancelled Docker descendant is still alive")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDockerRunnerReportsMissingExecutable(t *testing.T) {
	runner := NewDockerRunner(filepath.Join(t.TempDir(), "missing"), t.TempDir(), nil, nil)
	_, err := runner.Run(t.Context(), t.TempDir(), "", false, "build")
	var problem *DockerCommandError
	if !errors.As(err, &problem) || problem.Code != "DOCKER_NOT_FOUND" {
		t.Fatal(err)
	}
}
