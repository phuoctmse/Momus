package compare

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

const (
	readyPollInterval      = 300 * time.Millisecond
	consecutivePassesReady = 2
	shownLogLines          = 25
	exitKilled             = 137
	stopTimeTolerance      = 200 * time.Millisecond
)

type Probe struct {
	Ran, OK, CommandMissing bool
	Output, Stdout, Stderr  string
}

func (p Probe) showsSameAs(first Probe) bool {
	if first.Stdout == "" {
		return p.Output == first.Output
	}

	return p.Stdout == first.Stdout
}

func (p Probe) showsNothing(first Probe) bool {
	return p.Output == "" || (p.Stdout == "" && first.Stdout != "")
}

type Ending struct {
	StopTime time.Duration
	ExitCode int
	Killed   bool
}

type Facts struct {
	Ending

	Started        bool
	StartError     string
	ReadyAt        time.Time
	Write          Probe
	Read           Probe
	Health         Probe
	HasHealthcheck bool
	UIDs           []string
	UIDError       string
	Ports          []string
	PortsError     string
	Volumes        map[string]Tally
	Files          map[string]engine.File
	Strays         []Stray
	Restarted      bool
	RestartError   string
	ReadAgain      Probe
	WriteAgain     Probe
}

func (f Facts) volumeFiles() int {
	files := 0
	for _, tally := range f.Volumes {
		files += tally.Files
	}

	return files
}

func (f Facts) keepsData() bool {
	return f.ReadAgain.OK && f.ReadAgain.showsSameAs(f.Read)
}

func (r *runner) observe(ctx context.Context, side subject) (Facts, error) {
	facts := Facts{Volumes: map[string]Tally{}, HasHealthcheck: hasHealthcheck(side.config)}

	name := "momus-" + r.runID + "-" + side.side
	first, second := name+"-1", name+"-2"

	defer r.removeContainer(ctx, first)

	err := r.runFromEmpty(ctx, first, side, &facts)
	if err != nil || !facts.Started {
		return facts, err
	}

	r.removeContainer(ctx, first)

	if len(r.options.Volumes) == 0 {
		return facts, nil
	}

	r.logf("%s: recreating the container on the same volumes", side.side)

	defer r.removeContainer(ctx, second)

	err = r.runOnOwnData(ctx, second, side, &facts)

	return facts, err
}

func hasHealthcheck(config engine.ImageConfig) bool {
	return config.Healthcheck != nil && len(config.Healthcheck.Test) > 0 && config.Healthcheck.Test[0] != "NONE"
}

func (r *runner) runFromEmpty(ctx context.Context, name string, side subject, facts *Facts) error {
	id, err := r.create(ctx, name, side.image, side.volumes)
	if err != nil {
		return err
	}

	r.logf("%s: starting %s", side.side, side.image)

	start, err := r.startUntilReady(ctx, id)
	if err != nil {
		return err
	}

	facts.StartError = start.failure

	facts.Started = facts.StartError == ""
	if !facts.Started {
		return nil
	}

	if err = r.runProbes(ctx, id, facts); err == nil {
		err = r.readPorts(ctx, id, side, facts)
	}

	running, err := r.inspectAfter(ctx, id, err)
	if err != nil {
		return err
	}

	if !running.State.Running {
		facts.Started, facts.StartError = false, r.exitedAfterReady(ctx, running)

		return nil
	}

	facts.ReadyAt = running.State.StartedAt.Add(start.took)

	r.logf("%s: stopping, then checking where data went", side.side)

	if facts.Ending, err = r.stop(ctx, id); err != nil {
		return err
	}

	return r.findWrittenData(ctx, id, running.Mounts, facts)
}

func (r *runner) runOnOwnData(ctx context.Context, name string, side subject, facts *Facts) error {
	id, err := r.create(ctx, name, side.image, side.volumes)
	if err != nil {
		return err
	}

	start, err := r.startUntilReady(ctx, id)
	if err != nil {
		return err
	}

	facts.RestartError = start.failure

	facts.Restarted = facts.RestartError == ""
	if !facts.Restarted {
		return r.docker.Stop(ctx, id, r.options.StopGrace)
	}

	facts.ReadAgain, err = r.probe(ctx, id, r.options.Read)
	if err == nil && side.side == newSide {
		facts.WriteAgain, err = r.probe(ctx, id, r.options.Write)
	}

	running, err := r.inspectAfter(ctx, id, err)
	if err != nil {
		return err
	}

	if !running.State.Running {
		facts.Restarted, facts.RestartError = false, r.exitedAfterReady(ctx, running)
	}

	return r.docker.Stop(ctx, id, r.options.StopGrace)
}

func (r *runner) inspectAfter(ctx context.Context, id string, probeErr error) (engine.Container, error) {
	container, err := r.docker.Inspect(ctx, id)
	if probeErr != nil && (err != nil || container.State.Running) {
		return container, probeErr
	}

	return container, err
}

func (r *runner) exitedAfterReady(ctx context.Context, container engine.Container) string {
	return fmt.Sprintf("became ready, then exited with code %d%s",
		container.State.ExitCode, r.logTail(ctx, container.ID))
}

func (r *runner) create(ctx context.Context, name, image string, volumes map[string]string) (string, error) {
	network := "none"
	if r.options.AllowNetwork {
		network = "bridge"
	}

	spec := engine.Spec{
		Name: name, Image: image, User: r.options.User, Network: network,
		Env: r.options.Env, Command: r.options.Command,
		ReadOnly: r.options.ReadOnly, CapDrop: r.options.CapDrop, Memory: r.options.Memory,
	}
	for _, path := range r.options.Volumes {
		spec.Mounts = append(spec.Mounts, engine.Mount{Type: "volume", Source: volumes[path], Target: path})
	}

	id, err := r.docker.Create(context.WithoutCancel(ctx), spec)
	if err != nil {
		return "", err
	}

	return id, ctx.Err()
}

type startup struct {
	failure string
	took    time.Duration
}

func (r *runner) startUntilReady(ctx context.Context, id string) (startup, error) {
	if err := r.docker.Start(ctx, id); err != nil {
		if ctx.Err() != nil {
			return startup{}, ctx.Err()
		}

		return startup{failure: "Docker could not start it: " + firstLine(err.Error())}, nil
	}

	started := time.Now()
	failure, err := r.waitUntilReady(ctx, id)

	return startup{failure, time.Since(started)}, err
}

func (r *runner) waitUntilReady(ctx context.Context, id string) (string, error) {
	started, passes := time.Now(), 0

	for {
		answer, err := r.askReadiness(ctx, id, started)
		if err != nil || answer.failure != "" {
			return answer.failure, err
		}

		if answer.ready {
			passes++
		} else {
			passes = 0
		}

		if passes >= consecutivePassesReady {
			return "", nil
		}

		if time.Since(started) > r.options.Timeout {
			return fmt.Sprintf("not ready after %s (%s)%s", r.options.Timeout, answer.detail, r.logTail(ctx, id)), nil
		}

		if err = pause(ctx, readyPollInterval); err != nil {
			return "", err
		}
	}
}

func pause(ctx context.Context, duration time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(duration):
		return nil
	}
}

type readiness struct {
	ready   bool
	detail  string
	failure string
}

func (r *runner) askReadiness(ctx context.Context, id string, started time.Time) (readiness, error) {
	container, err := r.docker.Inspect(ctx, id)
	if err != nil {
		return readiness{}, err
	}

	state := container.State

	switch {
	case !state.Running:
		return readiness{failure: fmt.Sprintf("exited with code %d%s", state.ExitCode, r.logTail(ctx, id))}, nil
	case len(r.options.Ready) > 0:
		return r.askReadyCommand(ctx, id, container.Config.Image)
	case state.Health != nil:
		return readiness{
			ready:  state.Health.Status == "healthy",
			detail: "health status is " + state.Health.Status,
		}, nil
	default:
		return readiness{ready: time.Since(started) >= r.options.Settle, detail: "no answer yet"}, nil
	}
}

func (r *runner) askReadyCommand(ctx context.Context, id, image string) (readiness, error) {
	result, err := r.docker.Exec(ctx, id, r.options.Ready)

	switch {
	case ctx.Err() != nil && err != nil:
		return readiness{}, ctx.Err()
	case err != nil:
		return readiness{detail: firstLine(err.Error())}, nil
	case result.CommandMissing:
		return readiness{}, fmt.Errorf("the -ready command is not in %s; use one that both images have: %s",
			image, firstLine(result.Output))
	default:
		return readiness{ready: result.Code == 0, detail: firstLine(result.Output)}, nil
	}
}

func (r *runner) logTail(ctx context.Context, id string) string {
	output, err := r.docker.Logs(ctx, id, shownLogLines+1)
	lines, title := strings.Split(strings.TrimRight(output, "\n"), "\n"), "last log lines"

	if hidden := len(lines) - shownLogLines; hidden > 0 {
		lines, title = lines[hidden:], title+", earlier ones are left out"
	}

	excerpt := strings.TrimSpace(strings.Join(lines, "\n"))
	if err != nil || excerpt == "" {
		return ""
	}

	return "; " + title + ":\n" + excerpt
}

func (r *runner) runProbes(ctx context.Context, id string, facts *Facts) error {
	var err error

	if facts.Write, err = r.probe(ctx, id, r.options.Write); err != nil {
		return err
	}

	if facts.Read, err = r.probe(ctx, id, r.options.Read); err != nil {
		return err
	}

	if facts.Health, err = r.probe(ctx, id, r.options.Health); err != nil {
		return err
	}

	facts.UIDs, err = r.docker.UIDs(ctx, id)
	if engine.IsInternalError(err) {
		facts.UIDError = "Docker could not read the uid: " + said(Probe{Output: err.Error()})

		return nil
	}

	return err
}

func (r *runner) probe(ctx context.Context, id string, argv []string) (Probe, error) {
	if len(argv) == 0 {
		return Probe{}, nil
	}

	result, err := r.docker.Exec(ctx, id, argv)
	if err != nil {
		return Probe{}, err
	}

	return Probe{
		Ran: true, OK: result.Code == 0, CommandMissing: result.CommandMissing,
		Output: result.Output, Stdout: result.Stdout, Stderr: result.Stderr,
	}, nil
}

func (r *runner) stop(ctx context.Context, id string) (Ending, error) {
	begin := time.Now()

	if err := r.docker.Stop(ctx, id, r.options.StopGrace); err != nil {
		return Ending{}, err
	}

	ending := Ending{StopTime: time.Since(begin)}

	stopped, err := r.docker.Inspect(ctx, id)
	if err != nil {
		return ending, err
	}

	ending.ExitCode = stopped.State.ExitCode
	ending.Killed = ending.ExitCode == exitKilled && ending.StopTime >= r.options.StopGrace-stopTimeTolerance

	return ending, nil
}

func (r *runner) removeContainer(ctx context.Context, name string) {
	ctx, cancel := cleanupContext(ctx)
	defer cancel()

	if err := r.docker.RemoveWithAnonymousVolumes(ctx, name); err != nil && !engine.IsNotFound(err) {
		r.logf("could not remove container %s: %v (run: momus clean)", name, err)
	}
}
