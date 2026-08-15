package plugin

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

type RPCClient struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    *bufio.Reader
	stderr    io.ReadCloser
	timeout   time.Duration
	verbose   bool
	mu        sync.Mutex
	nextID    int64
	closed    bool
}

func NewRPCClient(cmdPath string, timeout time.Duration, verbose bool) (*RPCClient, error) {
	cmd := exec.Command(cmdPath)
	
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("create stdin pipe: %w", err)
	}
	
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, fmt.Errorf("create stdout pipe: %w", err)
	}
	
	stderr, err := cmd.StderrPipe()
	if err != nil {
		stdin.Close()
		stdout.Close()
		return nil, fmt.Errorf("create stderr pipe: %w", err)
	}
	
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		stderr.Close()
		return nil, fmt.Errorf("start plugin: %w", err)
	}
	
	client := &RPCClient{
		cmd:     cmd,
		stdin:   stdin,
		stdout:  bufio.NewReader(stdout),
		stderr:   stderr,
		timeout: timeout,
		verbose: verbose,
	}
	
	go client.forwardStderr()
	
	return client, nil
}

func (c *RPCClient) forwardStderr() {
	buf := make([]byte, 4096)
	for {
		n, err := c.stderr.Read(buf)
		if err != nil {
			return
		}
		if c.verbose && n > 0 {
			fmt.Fprintf(LogWriter, "[plugin-stderr] %s", string(buf[:n]))
		}
	}
}

var LogWriter io.Writer = io.Discard

func (c *RPCClient) Call(method string, params interface{}, result interface{}) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return fmt.Errorf("client closed")
	}
	c.mu.Unlock()

	id := atomic.AddInt64(&c.nextID, 1)

	req := JSONRPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
		ID:      id,
	}

	reqBytes, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}

	responseChan := make(chan *JSONRPCResponse, 1)
	errChan := make(chan error, 1)

	go func() {
		c.mu.Lock()
		defer c.mu.Unlock()

		if _, err := c.stdin.Write(append(reqBytes, '\n')); err != nil {
			errChan <- fmt.Errorf("write request: %w", err)
			return
		}

		line, err := c.stdout.ReadBytes('\n')
		if err != nil {
			errChan <- fmt.Errorf("read response: %w", err)
			return
		}

		var resp JSONRPCResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			errChan <- fmt.Errorf("unmarshal response: %w", err)
			return
		}

		responseChan <- &resp
	}()

	select {
	case resp := <-responseChan:
		if resp.Error != nil {
			return fmt.Errorf("plugin error: %s (code: %d)", resp.Error.Message, resp.Error.Code)
		}
		if result != nil {
			resultBytes, err := json.Marshal(resp.Result)
			if err != nil {
				return fmt.Errorf("marshal result: %w", err)
			}
			if err := json.Unmarshal(resultBytes, result); err != nil {
				return fmt.Errorf("unmarshal result: %w", err)
			}
		}
		return nil
	case err := <-errChan:
		return err
	case <-time.After(c.timeout):
		return fmt.Errorf("rpc call timeout after %v", c.timeout)
	}
}

func (c *RPCClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	
	if c.closed {
		return nil
	}
	c.closed = true
	
	c.stdin.Close()
	c.stderr.Close()
	
	if err := c.cmd.Process.Kill(); err != nil {
		return err
	}
	return c.cmd.Wait()
}
