package brume

import "net/http"

// sessionWriter saves the session exactly once, just before the first
// WriteHeader or Write (cookies set after the header are lost), or at the end
// of the request when nothing was written.
type sessionWriter struct {
	http.ResponseWriter
	save        func()
	saved       bool
	wroteHeader bool
	status      int
}

func (w *sessionWriter) commit() {
	if !w.saved {
		w.saved = true
		w.save()
	}
}

func (w *sessionWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.commit()
		w.wroteHeader = true
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *sessionWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *sessionWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *sessionWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
