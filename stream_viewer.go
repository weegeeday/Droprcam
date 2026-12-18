package main

import (
	"errors"
	"io"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bluenviron/gortsplib/v4"
	"github.com/bluenviron/gortsplib/v4/pkg/base"
	"github.com/bluenviron/gortsplib/v4/pkg/headers"
	"github.com/bluenviron/gortsplib/v4/pkg/liberrors"
)

type rtspListener struct{ net.Listener }

func listenRTSP(network, address string) (net.Listener, error) {
	ln, err := net.Listen(network, address)
	if err != nil {
		return nil, err
	}
	return rtspListener{ln}, nil
}

func (l rtspListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &rtspConn{Conn: conn}, nil
}

// gortsplib v4.10.6 ignores write errors on interleaved media. A partial
// frame cannot be followed by another frame on the same TCP byte stream.
type rtspConn struct {
	net.Conn
	releaseSetup func() // accessed only on this connection’s request goroutine
	writeMu      sync.Mutex
	once         sync.Once
	writeErr     error
	closeErr     error
	playing      atomic.Pointer[gortsplib.ServerSession]
}

func (c *rtspConn) Write(p []byte) (int, error) {
	// RTSP replies and interleaved media share the socket. Close it before
	// releasing another writer after an incomplete write.
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	n, err := c.Conn.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		c.closeWithError(err)
	}
	return n, err
}

func (c *rtspConn) Close() error {
	return c.closeWithError(nil)
}

func (c *rtspConn) closeWithError(err error) error {
	c.once.Do(func() {
		c.writeErr = err
		c.closeErr = c.Conn.Close()
		// SETUP may still have a separate control connection. Losing the
		// PLAY connection ends its interleaved session in either case.
		if session := c.playing.Load(); session != nil {
			session.Close()
		}
	})
	return c.closeErr
}

// Parser errors can contain the complete request URL, including credentials.
func rtspCloseReason(err error) string {
	switch err.(type) {
	case *net.OpError, liberrors.ErrServerTerminated, liberrors.ErrServerSessionNotInUse,
		liberrors.ErrServerSessionTimedOut, liberrors.ErrServerSessionTornDown:
		return err.Error()
	}
	switch {
	case errors.Is(err, io.EOF):
		return "EOF"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected EOF"
	case errors.Is(err, net.ErrClosed):
		return "connection closed"
	default:
		return "RTSP protocol error"
	}
}

func (f *videoFeed) OnConnClose(c *gortsplib.ServerHandlerOnConnCloseCtx) {
	conn := c.Conn.NetConn().(*rtspConn)
	// gortsplib closes the socket before invoking this callback.
	if conn.writeErr != nil {
		log.Printf("RTSP connection peer=%s closed: first_write_error=%q reason=%q", conn.RemoteAddr(), conn.writeErr, rtspCloseReason(c.Error))
	} else {
		log.Printf("RTSP connection peer=%s closed: reason=%q", conn.RemoteAddr(), rtspCloseReason(c.Error))
	}
}

type rtspViewer struct {
	id          uint32
	peer        string
	tcp         *rtspConn
	queueDrops  atomic.Uint64
	stopReports chan struct{}
	reportsDone chan struct{}
}

func (f *videoFeed) OnSessionOpen(c *gortsplib.ServerHandlerOnSessionOpenCtx) {
	v := &rtspViewer{
		id: f.nextViewer.Add(1), peer: c.Conn.NetConn().RemoteAddr().String(),
		stopReports: make(chan struct{}), reportsDone: make(chan struct{}),
	}
	c.Session.SetUserData(v)
}

func (f *videoFeed) OnPlay(c *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	v := c.Session.UserData().(*rtspViewer)
	transport := *c.Session.SetuppedTransport()
	if c.Session.State() != gortsplib.ServerSessionStatePlay {
		v.peer = c.Conn.NetConn().RemoteAddr().String()
		if transport == gortsplib.TransportTCP {
			v.tcp = c.Conn.NetConn().(*rtspConn)
			v.tcp.playing.Store(c.Session)
		}
		log.Printf("RTSP viewer=%d peer=%s playing transport=%v", v.id, v.peer, transport)
	}
	return &base.Response{StatusCode: base.StatusOK}, nil
}

// The publisher and RTCP sender can both encounter a full viewer queue.
func (f *videoFeed) OnStreamWriteError(c *gortsplib.ServerHandlerOnStreamWriteErrorCtx) {
	v := c.Session.UserData().(*rtspViewer)
	// This callback runs inside the shared publisher. Never wait for syslog here.
	if v.queueDrops.Add(1) == 1 {
		go v.reportQueueDrops(v.peer)
	}
}

func (v *rtspViewer) reportQueueDrops(peer string) {
	defer close(v.reportsDone)
	last := uint64(1)
	log.Printf("RTSP viewer=%d peer=%s queue_drops_total=1 (write queue is full)", v.id, peer)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if n := v.queueDrops.Load(); n != last {
				log.Printf("RTSP viewer=%d peer=%s queue_drops_total=%d (write queue is full)", v.id, peer, n)
				last = n
			}
		case <-v.stopReports:
			return
		}
	}
}

func (f *videoFeed) OnSessionClose(c *gortsplib.ServerHandlerOnSessionCloseCtx) {
	v := c.Session.UserData().(*rtspViewer)
	if v.tcp != nil {
		v.tcp.playing.CompareAndSwap(c.Session, nil)
	}
	drops := v.queueDrops.Load()
	if drops != 0 {
		close(v.stopReports)
		<-v.reportsDone
	}
	log.Printf("RTSP viewer=%d peer=%s closed: queue_drops_total=%d reason=%q", v.id, v.peer, drops, rtspCloseReason(c.Error))
}

// v4.10.6 publishes a UDP reader before its media map is initialized.
// Only UDP clients at the same address inspect that map for port reuse.
// Include waiters in refs so two requests can never use different locks.
type udpSetup struct {
	mu   sync.Mutex
	refs int
}

func (f *videoFeed) OnRequest(conn *gortsplib.ServerConn, req *base.Request) {
	if req.Method != base.Setup {
		return
	}
	var transports headers.Transports
	if transports.Unmarshal(req.Header["Transport"]) != nil {
		return
	}
	// TCP is always supported. UDP is first when a UDP setup is possible.
	if len(transports) == 0 || transports[0].Protocol == headers.TransportProtocolTCP {
		return
	}
	c := conn.NetConn().(*rtspConn)
	peer, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	f.setupMu.Lock()
	if f.udpSetups == nil {
		f.udpSetups = make(map[string]*udpSetup)
	}
	guard := f.udpSetups[peer]
	if guard == nil {
		guard = &udpSetup{}
		f.udpSetups[peer] = guard
	}
	guard.refs++
	f.setupMu.Unlock()

	guard.mu.Lock()
	c.releaseSetup = func() {
		guard.mu.Unlock()
		f.setupMu.Lock()
		guard.refs--
		if guard.refs == 0 {
			delete(f.udpSetups, peer)
		}
		f.setupMu.Unlock()
	}
}

func (f *videoFeed) OnResponse(conn *gortsplib.ServerConn, _ *base.Response) {
	c := conn.NetConn().(*rtspConn)
	if c.releaseSetup != nil {
		c.releaseSetup()
		c.releaseSetup = nil
	}
}
