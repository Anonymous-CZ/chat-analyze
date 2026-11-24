package server

import (
	"net"
	"net/http"
	"strconv"
	"time"
)

// Listen 在 addr 上监听并立即开始服务；端口被占用时自动向后顺延最多 10 个端口。
//
// 返回的 *http.Server 的 Addr 是真实监听地址，up 命令用它打开浏览器。
// 调用方不再需要调用 ListenAndServe（否则会二次监听）。
func (s *Server) Listen(addr string) (*http.Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		host, port, splitErr := net.SplitHostPort(addr)
		if splitErr != nil {
			return nil, err
		}
		base, convErr := strconv.Atoi(port)
		if convErr != nil {
			return nil, err
		}
		for i := 1; i <= 10 && ln == nil; i++ {
			try := net.JoinHostPort(host, strconv.Itoa(base+i))
			if l, e := net.Listen("tcp", try); e == nil {
				ln = l
			}
		}
		if ln == nil {
			return nil, err
		}
	}

	srv := &http.Server{
		Addr:              ln.Addr().String(),
		Handler:           s.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}
	go func() { _ = srv.Serve(ln) }()
	return srv, nil
}
