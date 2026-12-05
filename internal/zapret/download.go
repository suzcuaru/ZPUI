package zapret

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

)


func downloadFile(url, filepath string) error {
	return downloadFileWithProgress(url, filepath, nil)
}

func downloadFileWithProgress(url, filepath string, progressFn ProgressFn) error {
	transport := &http.Transport{
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	client := &http.Client{
		Timeout:   10 * time.Minute,
		Transport: transport,
	}

	var lastErr error
	for i := 0; i < 3; i++ {
		resp, err := client.Get(url)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(i+1) * 2 * time.Second)
			continue
		}

		if resp.StatusCode != 200 {
			resp.Body.Close()
			lastErr = fmt.Errorf("сервер вернул код %d", resp.StatusCode)
			time.Sleep(time.Duration(i+1) * 2 * time.Second)
			continue
		}

		out, err := os.Create(filepath)
		if err != nil {
			resp.Body.Close()
			return err
		}

		total := resp.ContentLength
		var written int64
		if progressFn != nil {
			_, err = io.Copy(out, io.TeeReader(resp.Body, &progressWriter{fn: progressFn, total: total, written: &written}))
		} else {
			_, err = io.Copy(out, resp.Body)
		}
		resp.Body.Close()
		out.Close()
		if err != nil {
			lastErr = err
			os.Remove(filepath)
			time.Sleep(time.Duration(i+1) * 2 * time.Second)
			continue
		}

		return nil
	}

	return fmt.Errorf("скачивание не удалось после 3 попыток: %w", lastErr)
}

type progressWriter struct {
	fn      ProgressFn
	total   int64
	written *int64
}

func (pw *progressWriter) Write(p []byte) (int, error) {
	n := len(p)
	*pw.written += int64(n)
	if pw.fn != nil {
		pw.fn(*pw.written, pw.total)
	}
	return n, nil
}
