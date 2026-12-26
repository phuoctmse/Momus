package compare

import (
	"testing"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

const readyAt = 1000

func fileOf(uid int, mode, modified int64) engine.File {
	return engine.File{UID: uid, Mode: mode, Modified: time.Unix(modified, 0)}
}

func folderOf(uid int, mode, modified int64) engine.File {
	folder := fileOf(uid, mode, modified)
	folder.Folder = true

	return folder
}

func TestJudgeWritingToOldData(t *testing.T) {
	t.Parallel()

	const (
		reads  = "the new image reads data written by the old one"
		folder = "runs as uid 999 and cannot write to /data (uid 1, mode 0755)"
	)

	cases := []judgeCase{
		{"owned by another uid", func(*situation) {}, Break, folder},
		{"nothing was read back", func(seen *situation) { seen.result.read = Probe{} }, Break, folder},
		{"the data is not seen either", func(seen *situation) {
			seen.result.read = answered("")
		}, Break, "does not see data"},
		{"the old image does not restart", func(seen *situation) {
			seen.oldFacts.Restarted = false
		}, Skip, "the old image does not restart"},
		{"the new image changed the owner", func(seen *situation) {
			seen.result.files["/data"] = folderOf(999, 0o755, 1)
		}, OK, reads},
		{"the folder is open to others", func(seen *situation) {
			seen.result.files["/data"] = folderOf(1, 0o777, 1)
		}, OK, reads},
		{"the file is open to its group", func(seen *situation) {
			seen.result.files["/data/value"] = fileOf(1, 0o664, 1)
		}, OK, reads},
		{"changed in place", func(seen *situation) {
			seen.newFacts.Files["/data"] = folderOf(999, 0o755, readyAt-1)
		}, Break, "cannot write to /data/value (uid 1, mode 0644)"},
		{"written only before it was ready", func(seen *situation) {
			seen.newFacts.Files["/data/value"] = fileOf(999, 0o644, readyAt-1)
		}, OK, reads},
		{"written by another user of the container", func(seen *situation) {
			seen.newFacts.Files["/data/value"] = fileOf(5, 0o644, readyAt)
		}, OK, reads},
		{"written in a folder that the old image does not have", func(seen *situation) {
			seen.newFacts.Files = map[string]engine.File{"/data/sub/value": fileOf(999, 0o644, readyAt)}
		}, Break, folder},
		{"runs as root", func(seen *situation) { seen.newFacts.UIDs = []string{"0", "999"} }, OK, reads},
		{"the uid is not known", func(seen *situation) { seen.newFacts.UIDs = nil }, OK, reads},
	}

	for i, test := range cases {
		cases[i].change = func(seen *situation) {
			seen.newFacts.Files = map[string]engine.File{
				"/data": folderOf(999, 0o755, readyAt), "/data/value": fileOf(999, 0o644, readyAt),
			}
			seen.result.files = map[string]engine.File{
				"/data": folderOf(1, 0o755, 1), "/data/value": fileOf(1, 0o644, 1),
			}

			test.change(seen)
		}
	}

	expectCases(t, checkOldData, cases)
}

func TestJudgeTheSecondWrite(t *testing.T) {
	t.Parallel()

	expectCases(t, checkOldData, []judgeCase{
		{"fails only on the old data", func(seen *situation) {
			seen.newFacts.WriteAgain, seen.result.write = answered(""), failed("permission denied")
		}, Break, "not on the new image's own data: permission denied"},
		{"fails on both", func(seen *situation) {
			seen.newFacts.WriteAgain, seen.result.write = failed("exists"), failed("exists")
		}, OK, "reads data written by the old one"},
	})
}

func TestJudgeStoppingOnOldData(t *testing.T) {
	t.Parallel()

	killed := func(seen *situation) {
		seen.result.ending.Killed = true
	}

	expectCases(t, checkOldData, []judgeCase{
		{"killed only on the old data", killed, Note, "killed after 10s; on its own data it stops in 0.5s"},
		{"killed only on the old data, after a new warning", func(seen *situation) {
			killed(seen)
			seen.result.read = answeredWithWarning("42", "collation changed\nHINT")
		}, Note, "reads data written by the old one, but also prints: collation changed; " +
			"it did not stop on that data and was killed after 10s; on its own data it stops in 0.5s"},
		{"killed on both", func(seen *situation) {
			killed(seen)
			seen.newFacts.Killed = true
		}, OK, "reads data written by the old one"},
		{"killed, but nothing was read", func(seen *situation) {
			killed(seen)
			seen.result.read = Probe{}
		}, Skip, "add -write and -read"},
	})
}
