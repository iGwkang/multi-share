package stun

import (
	"log/slog"
	"net"

	pionstun "github.com/pion/stun/v3"
)

// Server 为基于 pion/stun 的轻量内置 UDP STUN Binding 服务。
type Server struct {
	conn *net.UDPConn
	done chan struct{}
}

// Start 在指定 UDP 地址启动 STUN 服务。
func Start(listenAddr string) (*Server, error) {
	addr, err := net.ResolveUDPAddr("udp", listenAddr)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return nil, err
	}
	s := &Server{conn: conn, done: make(chan struct{})}
	go s.serve()
	return s, nil
}

// Addr 返回实际监听地址（测试传 :0 时可获取真实端口）。
func (s *Server) Addr() string {
	if s == nil || s.conn == nil {
		return ""
	}
	return s.conn.LocalAddr().String()
}

func (s *Server) serve() {
	defer close(s.done)
	buf := make([]byte, 1500)
	for {
		n, raddr, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if !pionstun.IsMessage(buf[:n]) {
			continue
		}
		var req pionstun.Message
		if err := pionstun.Decode(buf[:n], &req); err != nil {
			continue
		}
		if req.Type != pionstun.BindingRequest {
			continue
		}
		resp, err := pionstun.Build(
			&req,
			pionstun.BindingSuccess,
			&pionstun.XORMappedAddress{
				IP:   raddr.IP,
				Port: raddr.Port,
			},
			pionstun.Fingerprint,
		)
		if err != nil {
			slog.Debug("构造 STUN 响应失败", "err", err)
			continue
		}
		_, _ = s.conn.WriteToUDP(resp.Raw, raddr)
	}
}

// Close 关闭内置 STUN 监听。
func (s *Server) Close() error {
	if s == nil || s.conn == nil {
		return nil
	}
	err := s.conn.Close()
	<-s.done
	return err
}
