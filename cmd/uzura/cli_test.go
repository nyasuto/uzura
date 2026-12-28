package main

import (
	"bufio"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestMain lets the test binary stand in for the uzura command, so that the
// tests see its output and exit code.
func TestMain(m *testing.M) {
	if os.Getenv("UZURA_TEST_COMMAND") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

func uzura(args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "UZURA_TEST_COMMAND=1")
	return cmd
}

// Scripts of a page run only when asked for.
func TestFetchScripts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			fmt.Fprint(w, `<p>please wait</p><script>location.href = "http://127.0.0.1:1/"</script>`)
			return
		}
		fmt.Fprint(w, `<p id="p">static</p><script>document.getElementById("p").textContent = "ran"</script>`)
	}))
	defer srv.Close()
	tests := []struct {
		args            []string
		stdout, warning string
	}{
		{[]string{srv.URL}, "static", ""},
		{[]string{"--js", srv.URL}, "ran", ""},
		{[]string{"--js", srv.URL + "/away"}, "please wait", "could not go on to http://127.0.0.1:1/"},
	}
	for _, tt := range tests {
		cmd := uzura(append([]string{"fetch", "--format", "markdown"}, tt.args...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.Output()
		if err != nil || !strings.HasSuffix(string(stdout), "\n"+tt.stdout+"\n") {
			t.Errorf("%v: stdout = %q, err = %v", tt.args, stdout, err)
		}
		if got := stderr.String(); !strings.Contains(got, tt.warning) || tt.warning == "" && got != "" {
			t.Errorf("%v: stderr = %q", tt.args, got)
		}
	}
}

func TestFetchObeysRobots(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: *\nDisallow: /secret\n")
			return
		}
		fmt.Fprint(w, "<p>text</p>")
	}))
	defer srv.Close()
	tests := []struct {
		args    []string
		blocked bool
	}{
		{[]string{srv.URL + "/secret"}, false},
		{[]string{"--obey-robots", srv.URL + "/public"}, false},
		{[]string{"--obey-robots", srv.URL + "/secret"}, true},
	}
	for _, tt := range tests {
		out, err := uzura(append([]string{"fetch"}, tt.args...)...).CombinedOutput()
		if (err != nil) != tt.blocked || strings.Contains(string(out), "blocked by robots.txt") != tt.blocked {
			t.Errorf("%v: err = %v, output = %q, want blocked: %v", tt.args, err, out, tt.blocked)
		}
	}
}

// The CDP server has no authentication, so it must not listen to the network
// unless asked to.
func TestServeListensOnLoopback(t *testing.T) {
	cmd := uzura("serve", "--port", "0")
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	line, err := bufio.NewReader(stderr).ReadString('\n')
	if err != nil || !strings.Contains(line, " 127.0.0.1:") {
		t.Errorf("serve said %q (%v)", line, err)
	}
}
