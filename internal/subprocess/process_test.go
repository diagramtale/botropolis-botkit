// Tests of owning a spawned program to the end, against real processes.

package subprocess_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/subprocess"
)

// TestStopEndsTheProgramsChildrenToo checks stop ends the programs children
// too.
func TestStopEndsTheProgramsChildrenToo(test *testing.T) {
	var pidFile string = filepath.Join(test.TempDir(), "child.pid")
	// The shell starts a child that would outlive it, and records its pid.
	var command *exec.Cmd = exec.Command("sh", "-c", "sleep 300 & echo $! > "+pidFile+"; wait")
	var process *subprocess.OwnedProcess
	var err error
	process, err = subprocess.Start(command)
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	var childIdentifier int = waitForPid(test, pidFile)

	process.Stop(2 * time.Second)

	var deadline time.Time = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(childIdentifier, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	test.Fatalf("the child %d is still running after Stop", childIdentifier)
}

// TestStopGivesTheGracefulPathItsTime checks stop gives the graceful path
// its time.
func TestStopGivesTheGracefulPathItsTime(test *testing.T) {
	var marker string = filepath.Join(test.TempDir(), "cleaned")
	var command *exec.Cmd = exec.Command("sh", "-c",
		"trap 'touch "+marker+"; exit 0' TERM; while :; do sleep 0.05; done")
	var process *subprocess.OwnedProcess
	var err error
	process, err = subprocess.Start(command)
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	time.Sleep(200 * time.Millisecond)

	process.Stop(5 * time.Second)

	if _, err = os.Stat(marker); err != nil {
		test.Errorf("the program's TERM handler did not run before it ended: %v", err)
	}
}

// TestStopForcesAProgramThatIgnoresTerm checks stop forces a program that
// ignores Term.
func TestStopForcesAProgramThatIgnoresTerm(test *testing.T) {
	var command *exec.Cmd = exec.Command("sh", "-c", "trap '' TERM; while :; do sleep 0.05; done")
	var process *subprocess.OwnedProcess
	var err error
	process, err = subprocess.Start(command)
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	time.Sleep(200 * time.Millisecond)

	var started time.Time = time.Now()
	process.Stop(300 * time.Millisecond)
	var waited time.Duration
	if waited = time.Since(started); waited > 3*time.Second {
		test.Errorf("Stop took %s for a program ignoring TERM", waited)
	}
}

// TestAFailureQuotesWhatTheProgramSaid checks a failure quotes what the
// program said.
func TestAFailureQuotesWhatTheProgramSaid(test *testing.T) {
	var command *exec.Cmd = exec.Command("sh", "-c", "echo 'no such account' >&2; exit 3")
	var process *subprocess.OwnedProcess
	var err error
	process, err = subprocess.Start(command)
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	err = process.Wait()
	if err == nil {
		test.Fatal("Wait returned nil for a program that exited 3")
	}
	if !strings.Contains(err.Error(), "no such account") {
		test.Errorf("the failure %q does not quote the program's standard error", err)
	}
}

// TestASuccessIsNoFailure checks a success is no failure.
func TestASuccessIsNoFailure(test *testing.T) {
	var process *subprocess.OwnedProcess
	var err error
	process, err = subprocess.Start(exec.Command("sh", "-c", "echo fine >&2"))
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	if err = process.Wait(); err != nil {
		test.Errorf("Wait = %v for a program that exited 0", err)
	}
}

// waitForPid reads the pid a test program writes to path.
func waitForPid(test *testing.T, path string) int {
	test.Helper()
	var deadline time.Time = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var content []byte
		var err error
		content, err = os.ReadFile(path)
		if err == nil && len(strings.TrimSpace(string(content))) > 0 {
			var pid int
			pid, err = strconv.Atoi(strings.TrimSpace(string(content)))
			if err != nil {
				test.Fatalf("reading the child's pid: %v", err)
			}
			return pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	test.Fatal("the program never wrote its child's pid")
	return 0
}

// TestStartWithOutputAsSetKeepsOneFileForBothStreams checks start with
// output as set keeps one file for both streams.
func TestStartWithOutputAsSetKeepsOneFileForBothStreams(test *testing.T) {
	// Wrapping standard error for quoting would give it a pipe of its own,
	// and the two streams would then arrive in whatever order they were read.
	var output string = filepath.Join(test.TempDir(), "output")
	var file *os.File
	var err error
	file, err = os.Create(output)
	if err != nil {
		test.Fatalf("creating the output file: %v", err)
	}
	defer file.Close()
	var command *exec.Cmd = exec.Command("sh", "-c", "echo out; echo err >&2; echo after; exit 3")
	command.Stdout = file
	command.Stderr = file
	var process *subprocess.OwnedProcess
	process, err = subprocess.StartWithOutputAsSet(command)
	if err != nil {
		test.Fatalf("StartWithOutputAsSet: %v", err)
	}
	var exitCode int
	if exitCode = process.ExitCode(); exitCode != 3 {
		test.Errorf("ExitCode = %d, want 3", exitCode)
	}
	if command.Stderr != file {
		test.Error("standard error was replaced")
	}
	var written []byte
	written, err = os.ReadFile(output)
	if err != nil {
		test.Fatalf("reading the output: %v", err)
	}
	if string(written) != "out\nerr\nafter\n" {
		test.Errorf("the program wrote %q, want both streams in the order written", written)
	}
}

// TestAStoppedProgramsExitCodeSaysASignalEndedIt checks a stopped programs
// exit Code says a signal ended it.
func TestAStoppedProgramsExitCodeSaysASignalEndedIt(test *testing.T) {
	var process *subprocess.OwnedProcess
	var err error
	process, err = subprocess.StartWithOutputAsSet(exec.Command("sleep", "60"))
	if err != nil {
		test.Fatalf("StartWithOutputAsSet: %v", err)
	}
	process.Stop(time.Second)
	var exitCode int
	if exitCode = process.ExitCode(); exitCode != -1 {
		test.Errorf("ExitCode = %d after Stop, want -1", exitCode)
	}
}

// TestKillEndsTheGroupAtOnceWithoutTheGracefulPath checks kill ends the
// group at once without the graceful path.
func TestKillEndsTheGroupAtOnceWithoutTheGracefulPath(test *testing.T) {
	var folder string = test.TempDir()
	var marker string = filepath.Join(folder, "cleaned")
	var pidFile string = filepath.Join(folder, "child.pid")
	var command *exec.Cmd = exec.Command("sh", "-c",
		"trap 'touch "+marker+"; exit 0' TERM; sleep 300 & echo $! > "+pidFile+"; while :; do sleep 0.05; done")
	var process *subprocess.OwnedProcess
	var err error
	process, err = subprocess.Start(command)
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	var childIdentifier int = waitForPid(test, pidFile)
	process.Kill()
	var exitCode int
	if exitCode = process.ExitCode(); exitCode != -1 {
		test.Errorf("ExitCode = %d after Kill, want -1", exitCode)
	}
	if _, err = os.Stat(marker); err == nil {
		test.Error("the TERM handler ran: Kill gave the graceful path")
	}
	var deadline time.Time = time.Now().Add(2 * time.Second)
	for syscall.Kill(childIdentifier, 0) == nil {
		if time.Now().After(deadline) {
			test.Fatalf("the child %d is still running after Kill", childIdentifier)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
