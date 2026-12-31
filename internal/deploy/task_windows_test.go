package deploy

import (
	"strings"
	"testing"
)

// 任务每 5 分钟运行一次：不带 --background 的话，窗口会自己弹出来。
func TestTaskStartsInBackground(t *testing.T) {
	o := Options{ExePath: `C:\Program Files\R&D\rsagent.exe`, DataDir: `C:\My Data`, Listen: "127.0.0.1:7890"}
	now := taskXML(o, "me", "LeastPrivilege")
	const args = "<Arguments>ui --background --data-dir "
	if !strings.Contains(now, args) {
		t.Fatal("the task does not start in the background")
	}
	if _, changed := backgroundTask(now, o.ExePath); changed {
		t.Error("an up-to-date task was changed")
	}

	old := strings.Replace(now, " --background", "", 1)
	if got, changed := backgroundTask(old, strings.ToUpper(o.ExePath)); !changed || got != now {
		t.Errorf("old task not brought up to date (changed: %v)", changed)
	}
	for name, xml := range map[string]string{
		"another copy of the program": strings.Replace(old, "rsagent.exe</Command>", "old.exe</Command>", 1),
		"another command":             strings.Replace(old, "<Arguments>ui ", "<Arguments>uix ", 1),
		"characters lost in output":   strings.Replace(old, "My Data", "My ????", 1),
		"no output":                   "",
	} {
		if _, changed := backgroundTask(xml, o.ExePath); changed {
			t.Errorf("%s: the task was changed", name)
		}
	}
}
