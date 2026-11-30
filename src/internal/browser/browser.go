package browser

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/chromedp/chromedp"

	proc "asm/internal/process"
)

// Each isolated window owns an independent Chrome process group and private directory.
// Incognito alone would share cookies with other windows in the same instance.
type Browser struct {
	command   *exec.Cmd
	directory string
	done      <-chan struct{}
	once      sync.Once
	closeErr  error
	pipe      *chromedp.PipeConn
	hints     *loginHintClient
}

// OpenDisposable opens an isolated window without request interception.
func OpenDisposable(authorizationURL string) (*Browser, error) {
	return startDisposableBrowser(authorizationURL, false)
}

func startDisposableBrowser(authorizationURL string, controlled bool) (*Browser, error) {
	chrome, err := findChrome()
	if err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp("", "asm-browser-")
	if err != nil {
		return nil, fmt.Errorf("create temporary browser directory: %w", err)
	}
	args := []string{"--incognito", "--no-first-run", "--user-data-dir=" + directory}
	if controlled {
		args = append(args, "--remote-debugging-pipe")
	}
	command := exec.Command(chrome, append(args, authorizationURL)...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var pipe *chromedp.PipeConn
	if controlled {
		childR, parentW, err := os.Pipe()
		if err != nil {
			return nil, errors.Join(err, os.RemoveAll(directory))
		}
		parentR, childW, err := os.Pipe()
		if err != nil {
			childR.Close()
			parentW.Close()
			return nil, errors.Join(err, os.RemoveAll(directory))
		}
		defer childR.Close()
		defer childW.Close()
		command.ExtraFiles = []*os.File{childR, childW}
		pipe = chromedp.NewPipeConn(parentR, parentW)
	}
	if err := command.Start(); err != nil {
		if pipe != nil {
			pipe.Close()
		}
		return nil, errors.Join(fmt.Errorf("start Chrome: %w", err), os.RemoveAll(directory))
	}
	done := make(chan struct{})
	go func() {
		_ = command.Wait()
		close(done)
	}()
	return &Browser{command: command, directory: directory, done: done, pipe: pipe}, nil
}

// Close idempotently stops the owned process group and removes its temporary directory.
func (browser *Browser) Close() error {
	browser.once.Do(func() {
		if browser.hints != nil {
			browser.hints.cancel()
		}
		defer func() {
			if browser.hints != nil {
				browser.hints.close()
			} else if browser.pipe != nil {
				browser.pipe.Close()
			}
		}()
		if err := proc.SignalProcessGroup(browser.command, syscall.SIGTERM); err != nil {
			browser.closeErr = fmt.Errorf("close isolated browser: %w", err)
			return
		}
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-browser.done:
		case <-timer.C:
		}
		// Also terminate remaining helpers in this attempt's group, even if the
		// main browser has exited. Other Chrome instances are never signalled.
		if err := proc.SignalProcessGroup(browser.command, syscall.SIGKILL); err != nil {
			browser.closeErr = fmt.Errorf("terminate isolated browser: %w", err)
			return
		}
		select {
		case <-browser.done:
		case <-time.After(2 * time.Second):
			browser.closeErr = fmt.Errorf("isolated browser did not stop; temporary directory retained at %s", browser.directory)
			return
		}
		if err := os.RemoveAll(browser.directory); err != nil {
			browser.closeErr = fmt.Errorf("remove temporary browser directory: %w", err)
		}
	})
	return browser.closeErr
}

// Done closes when the owned browser process exits.
func (browser *Browser) Done() <-chan struct{} { return browser.done }
