package deploy

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// parseUnit reads a systemd unit into section → key → values.
func parseUnit(t *testing.T, name string) map[string]map[string][]string {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]map[string][]string{}
	sec := ""
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		l := strings.TrimSpace(sc.Text())
		switch {
		case l == "" || strings.HasPrefix(l, "#"):
		case strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]"):
			sec = l[1 : len(l)-1]
			out[sec] = map[string][]string{}
		default:
			k, v, ok := strings.Cut(l, "=")
			if !ok || sec == "" {
				t.Fatalf("%s:%d: not key=value in a section: %q", name, n, l)
			}
			out[sec][k] = append(out[sec][k], v)
		}
	}
	return out
}

func TestDeployFiles(t *testing.T) {
	jsd := parseUnit(t, "jsd.service")
	exec0 := strings.Join(jsd["Service"]["ExecStart"], " ")
	for _, want := range []string{"/usr/local/bin/jsd", "--data /var/lib/justshare", "--addr 127.0.0.1:8790",
		"--base https://js.btv.pw", "--content-base https://jsu.btv.pw", "--trust-cf"} {
		if !strings.Contains(exec0, want) {
			t.Errorf("jsd.service ExecStart lacks %q", want)
		}
	}
	for k, v := range map[string]string{"User": "justshare", "Restart": "on-failure", "NoNewPrivileges": "yes",
		"ProtectSystem": "strict", "ProtectHome": "yes", "PrivateTmp": "yes", "StateDirectory": "justshare"} {
		if got := jsd["Service"][k]; len(got) != 1 || got[0] != v {
			t.Errorf("jsd.service %s = %v, want %s", k, got, v)
		}
	}
	bk := parseUnit(t, "justshare-backup.service")
	if !strings.Contains(strings.Join(bk["Service"]["ExecStart"], " "), "jsd --data /var/lib/justshare backup") {
		t.Error("backup service does not run jsd backup")
	}
	tm := parseUnit(t, "justshare-backup.timer")
	if tm["Timer"]["OnCalendar"][0] != "*-*-* 03:30" || tm["Timer"]["Persistent"][0] != "true" {
		t.Errorf("timer: %v", tm["Timer"])
	}
	cf := parseUnit(t, "cloudflared-justshare.service")
	if !strings.Contains(cf["Service"]["ExecStart"][0], "--config /etc/cloudflared/justshare.yml tunnel run") {
		t.Errorf("cloudflared unit ExecStart: %v", cf["Service"]["ExecStart"])
	}
	yml, err := os.ReadFile("cloudflared-justshare.yml")
	if err != nil {
		t.Fatal(err)
	}
	y := string(yml)
	for _, want := range []string{"tunnel: justshare", "credentials-file: /etc/cloudflared/justshare.json",
		"hostname: js.btv.pw", "hostname: jsu.btv.pw", "service: http://127.0.0.1:8790"} {
		if !strings.Contains(y, want) {
			t.Errorf("cloudflared yml lacks %q", want)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(y), "- service: http_status:404") {
		t.Error("cloudflared ingress must end with the 404 catch-all")
	}
	if out, err := exec.Command("bash", "-n", "install.sh").CombinedOutput(); err != nil {
		t.Fatalf("install.sh: %v %s", err, out)
	}
}
