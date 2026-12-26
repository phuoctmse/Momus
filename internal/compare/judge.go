package compare

import (
	"cmp"
	"fmt"
	"strings"
)

const (
	checkStart     = "start"
	checkPlacement = "data placement"
	checkRecreate  = "recreate"
	checkOldData   = "old data"
	checkHealth    = "health command"
	checkPorts     = "ports"
	checkUser      = "user"
	checkShutdown  = "shutdown"
)

const maxListedPlaces = 4

const (
	kilobyte = 1 << 10
	megabyte = 1 << 20
)

func checkf(name string, status Status, format string, args ...any) Check {
	return Check{name, status, fmt.Sprintf(format, args...)}
}

func judge(oldFacts, newFacts Facts, result upgrade, options Options) []Check {
	if !newFacts.Started {
		checks := []Check{
			checkf(checkStart, Break, "the new image %s", newFacts.StartError),
			judgeOldData(oldFacts, newFacts, result, options),
		}

		for _, name := range []string{
			checkPlacement, checkRecreate, checkHealth, checkPorts, checkUser, checkShutdown,
		} {
			checks = append(checks, checkf(name, Skip, "the new image did not stay up"))
		}

		return checks
	}

	return []Check{
		checkf(checkStart, OK, "both start"),
		judgePlacement(oldFacts, newFacts, options.Volumes),
		judgeRecreate(oldFacts, newFacts, options.Volumes),
		judgeOldData(oldFacts, newFacts, result, options),
		judgeHealth(oldFacts, newFacts),
		judgePorts(oldFacts, newFacts),
		judgeUser(oldFacts, newFacts),
		judgeShutdown(oldFacts, newFacts, options),
	}
}

func judgePlacement(oldFacts, newFacts Facts, volumes []string) Check {
	if len(volumes) == 0 {
		return checkf(checkPlacement, Skip, "no volumes; name one with -v")
	}

	var lost, unused []string

	for _, path := range volumes {
		files := oldFacts.Volumes[path].Files
		if files == 0 {
			unused = append(unused, path)
		} else if newFacts.Volumes[path].Files == 0 {
			lost = append(lost,
				fmt.Sprintf("the old image wrote %d files to %s, the new one wrote none there", files, path))
		}
	}

	elsewhere := strings.Join(newPlaces(oldFacts.Strays, newFacts.Strays), ", ")

	switch {
	case len(lost) > 0 && elsewhere != "":
		return checkf(checkPlacement, Break, "%s; it wrote to %s instead, which is deleted with the container",
			strings.Join(lost, "; "), elsewhere)
	case len(lost) > 0:
		return checkf(checkPlacement, Break, "%s", strings.Join(lost, "; "))
	case elsewhere != "":
		return checkf(checkPlacement, Note, "the new image also writes outside the volumes: %s", elsewhere)
	case len(unused) == len(volumes) && len(oldFacts.Strays) > 0:
		return checkf(checkPlacement, Skip,
			"the old image wrote nothing to %s, but to %s; name the right folder with -v, or add -write",
			strings.Join(unused, ", "), strings.Join(newPlaces(nil, oldFacts.Strays), ", "))
	case len(unused) == len(volumes):
		return checkf(checkPlacement, Skip, "the old image wrote nothing to %s; add -write", strings.Join(unused, ", "))
	case len(unused) > 0:
		return checkf(checkPlacement, OK, "both write to %s; the old image wrote nothing to %s",
			strings.Join(minus(volumes, unused), ", "), strings.Join(unused, ", "))
	default:
		return checkf(checkPlacement, OK, "both write to %s", strings.Join(volumes, ", "))
	}
}

func newPlaces(oldStrays, newStrays []Stray) []string {
	known := map[string]bool{}
	for _, stray := range oldStrays {
		known[stray.Path] = true
	}

	var places []string

	for _, stray := range newStrays {
		if !known[stray.Path] {
			places = append(places, fmt.Sprintf("%s (%d files, %s)", stray.Path, stray.Files, formatSize(stray.Bytes)))
		}
	}

	return shorten(places)
}

func shorten(places []string) []string {
	if hidden := len(places) - maxListedPlaces; hidden > 0 {
		return append(places[:maxListedPlaces], fmt.Sprintf("%d more", hidden))
	}

	return places
}

func judgeRecreate(oldFacts, newFacts Facts, volumes []string) Check {
	switch {
	case len(volumes) == 0:
		return checkf(checkRecreate, Skip, "no volumes; name one with -v")
	case !oldFacts.Restarted:
		return checkf(checkRecreate, Skip, "the old image does not restart on its own data either")
	case !newFacts.Restarted:
		return checkf(checkRecreate, Break, "after recreating the container, the new image %s", newFacts.RestartError)
	case !oldFacts.Read.Ran:
		return checkf(checkRecreate, Skip,
			"both start again, but the data was not read back; add -write and -read")
	case !oldFacts.keepsData():
		return checkf(checkRecreate, Skip, "the old image does not keep the -write data either")
	default:
		return judgeKeptData(oldFacts, newFacts)
	}
}

func judgeKeptData(oldFacts, newFacts Facts) Check {
	switch {
	case newFacts.Write.CommandMissing || newFacts.Read.CommandMissing:
		return checkf(checkRecreate, Skip,
			"the -write or -read command is not in the new image; use one that both images have")
	case newFacts.Write.Ran && !newFacts.Write.OK:
		return checkf(checkRecreate, Break, "the -write command fails on the new image: %s",
			firstLine(newFacts.Write.Output))
	case !newFacts.Read.OK:
		return checkf(checkRecreate, Break, "the -read command fails on the new image: %s",
			firstLine(newFacts.Read.Output))
	case !newFacts.keepsData():
		return checkf(checkRecreate, Break,
			"DATA LOST: it was readable, then gone once the container was recreated (%s)", said(newFacts.ReadAgain))
	case !newFacts.Read.showsSameAs(oldFacts.Read) && newFacts.Read.showsNothing(oldFacts.Read):
		return checkf(checkRecreate, Break,
			"the -read command prints no data on the new image (%s), but %s on the old one",
			said(newFacts.Read), said(oldFacts.Read))
	default:
		return compareKeptData(oldFacts.Read, newFacts.Read, newFacts.ReadAgain)
	}
}

func compareKeptData(oldRead, newRead, newReadAgain Probe) Check {
	between, afterwards := newRead.rearranged(oldRead), newReadAgain.rearranged(newRead)
	if afterwards != "" {
		afterwards = "the new image prints its lines " + afterwards + " after the container is recreated"
	}

	switch {
	case !newRead.showsSameLinesAs(oldRead):
		detail := fmt.Sprintf(
			"each keeps what it shows, but the -read command prints %s on the old image and %s on the new one",
			said(oldRead), said(newRead))
		if afterwards != "" {
			detail += "; " + afterwards
		}

		return checkf(checkRecreate, Note, "%s", detail)
	case between != "":
		return checkf(checkRecreate, Note,
			"data survives in both, but the new image prints the lines of the old one %s", between)
	case afterwards != "":
		return checkf(checkRecreate, Note, "data survives in both, but %s", afterwards)
	default:
		return checkf(checkRecreate, OK, "data survives in both")
	}
}

func judgeOldData(oldFacts, newFacts Facts, result upgrade, options Options) Check {
	check := judgeReadingOldData(oldFacts, result)
	if check.Status == Break || !result.ran || !oldFacts.Restarted {
		return check
	}

	places := unwritable(newFacts, result.files)

	switch {
	case len(places) > 0:
		return checkf(checkOldData, Break, "the new image runs as uid %s and cannot write to %s, left by the old one",
			strings.Join(newFacts.UIDs, ","), strings.Join(places, ", "))
	case newFacts.WriteAgain.OK && !result.write.OK:
		return checkf(checkOldData, Break,
			"the -write command fails on data written by the old image, but not on the new image's own data: %s",
			said(result.write))
	case check.Status == Note && result.ending.Killed && !newFacts.Killed:
		return checkf(checkOldData, Note,
			"%s; it did not stop on that data and was killed after %s; on its own data it stops in %.1fs",
			check.Detail, options.StopGrace, newFacts.StopTime.Seconds())
	case check.Status == OK && result.ending.Killed && !newFacts.Killed:
		return checkf(checkOldData, Note,
			"the new image reads data written by the old one, but did not stop on it and was killed after %s; "+
				"on its own data it stops in %.1fs", options.StopGrace, newFacts.StopTime.Seconds())
	default:
		return check
	}
}

func judgeReadingOldData(oldFacts Facts, result upgrade) Check {
	switch {
	case !result.ran:
		return checkf(checkOldData, Skip, "the old image left no data to try")
	case !oldFacts.Restarted:
		return checkf(checkOldData, Skip, "the old image does not restart on its own data either")
	case result.startError != "":
		return checkf(checkOldData, Break, "on data written by the old image, the new image %s", result.startError)
	case !result.read.Ran:
		return checkf(checkOldData, Skip,
			"the new image starts on the old data, but it was not read back; add -write and -read")
	case result.read.CommandMissing:
		return checkf(checkOldData, Skip, "the -read command is not in the new image; use one that both images have")
	case !oldFacts.keepsData():
		return checkf(checkOldData, Skip, "the old image does not read the same from its own data either")
	case !result.read.OK:
		return checkf(checkOldData, Break,
			"the new image starts but does not see data written by the old one (%s)", said(result.read))
	case !result.read.showsSameLinesAs(oldFacts.Read):
		return judgeOtherLines(oldFacts.Read, result.read)
	default:
		return judgeSameLines(oldFacts.Read, result.read)
	}
}

func judgeOtherLines(oldRead, newRead Probe) Check {
	oldLines, newLines := oldRead.linesLike(oldRead), newRead.linesLike(oldRead)
	if len(oldLines) == 0 {
		return checkf(checkOldData, Break, "on data written by the old image, "+
			"the -read command prints %s on the new image, but nothing on the old one", said(newRead))
	}

	missing := withoutEach(oldLines, newLines)
	if len(missing) == 0 {
		return checkf(checkOldData, Break,
			"the new image prints all data written by the old image, but also more than the old one did: %s",
			shown(withoutEach(newLines, oldLines)[0]))
	}

	line := missing[0]
	loss := "this line of the old answer is missing: " + shown(line)

	if count := countOf(line, newLines); count > 0 {
		loss = fmt.Sprintf("it prints this line of the old answer less often, %d instead of %d times: %s",
			count, countOf(line, oldLines), shown(line))
	}

	return checkf(checkOldData, Break,
		"the new image starts but does not see data written by the old one (%s); %s", said(newRead), loss)
}

func judgeSameLines(oldRead, newRead Probe) Check {
	const reads = "the new image reads data written by the old one"

	change, warning := newRead.rearranged(oldRead), newRead.newWarning(oldRead)

	switch {
	case change != "" && warning != "":
		return checkf(checkOldData, Note, "%s, but prints its lines %s; it also prints: %s", reads, change, warning)
	case change != "":
		return checkf(checkOldData, Note, "%s, but prints its lines %s", reads, change)
	case warning != "":
		return checkf(checkOldData, Note, "%s, but also prints: %s", reads, warning)
	default:
		return checkf(checkOldData, OK, "%s", reads)
	}
}

func shown(line string) string {
	return cmp.Or(line, "(an empty line)")
}

func judgeHealth(oldFacts, newFacts Facts) Check {
	switch {
	case oldFacts.Health.Ran && !newFacts.Health.OK:
		return checkf(checkHealth, Break, "works on the old image, fails on the new one: %s", said(newFacts.Health))
	case oldFacts.Health.Ran:
		return checkf(checkHealth, OK, "works on both")
	case oldFacts.HasHealthcheck && !newFacts.HasHealthcheck:
		return checkf(checkHealth, Note, "the old image has a built-in HEALTHCHECK, the new one has none")
	default:
		return checkf(checkHealth, Skip, "add -health with the command from your Compose file")
	}
}

func judgePorts(oldFacts, newFacts Facts) Check {
	if reason := cmp.Or(oldFacts.PortsError, newFacts.PortsError); reason != "" {
		return checkf(checkPorts, Skip, "%s", reason)
	}

	closed := minus(oldFacts.Ports, newFacts.Ports)
	opened := minus(newFacts.Ports, oldFacts.Ports)

	switch {
	case len(closed) > 0:
		return checkf(checkPorts, Break, "the new image no longer listens on %s", strings.Join(closed, ", "))
	case len(opened) > 0:
		return checkf(checkPorts, Note, "the new image also listens on %s", strings.Join(opened, ", "))
	case len(oldFacts.Ports) == 0:
		return checkf(checkPorts, OK, "neither listens on a reachable port")
	default:
		return checkf(checkPorts, OK, "both listen on %s", strings.Join(oldFacts.Ports, ", "))
	}
}

func judgeUser(oldFacts, newFacts Facts) Check {
	if reason := cmp.Or(oldFacts.UIDError, newFacts.UIDError); reason != "" {
		return checkf(checkUser, Skip, "%s", reason)
	}

	oldUIDs, newUIDs := strings.Join(oldFacts.UIDs, ","), strings.Join(newFacts.UIDs, ",")
	if len(minus(oldFacts.UIDs, newFacts.UIDs))+len(minus(newFacts.UIDs, oldFacts.UIDs)) > 0 {
		return checkf(checkUser, Note, "uid %s became %s; files owned by the old uid may not be writable",
			oldUIDs, newUIDs)
	}

	return checkf(checkUser, OK, "both run as uid %s", oldUIDs)
}

func judgeShutdown(oldFacts, newFacts Facts, options Options) Check {
	switch {
	case newFacts.Killed && !oldFacts.Killed:
		return checkf(checkShutdown, Break,
			"the old image stops in %.1fs; the new one ignores the stop signal and is killed after %s",
			oldFacts.StopTime.Seconds(), options.StopGrace)
	case newFacts.Killed:
		return checkf(checkShutdown, Note, "both ignore the stop signal and get killed")
	case oldFacts.Killed:
		return checkf(checkShutdown, Note,
			"the old image ignores the stop signal and gets killed; the new one stops with exit code %d",
			newFacts.ExitCode)
	case oldFacts.ExitCode != newFacts.ExitCode:
		return checkf(checkShutdown, Note, "exit code %d became %d", oldFacts.ExitCode, newFacts.ExitCode)
	default:
		return checkf(checkShutdown, OK, "both stop on their own with exit code %d", oldFacts.ExitCode)
	}
}

func said(probe Probe) string {
	if line := firstLine(probe.Stdout); probe.OK && line != "" {
		return line
	}

	if line := firstLine(probe.Output); line != "" {
		return line
	}

	return "no output"
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")

	return line
}

func minus(values, removed []string) []string {
	drop := map[string]bool{}
	for _, value := range removed {
		drop[value] = true
	}

	var rest []string

	for _, value := range values {
		if !drop[value] {
			rest = append(rest, value)
		}
	}

	return rest
}

func formatSize(bytes int64) string {
	switch {
	case bytes >= megabyte:
		return fmt.Sprintf("%.1f MB", float64(bytes)/megabyte)
	case bytes >= kilobyte:
		return fmt.Sprintf("%.1f KB", float64(bytes)/kilobyte)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}
