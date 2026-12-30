package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/bluenviron/gortsplib/v4"
	"github.com/bluenviron/gortsplib/v4/pkg/base"
	"github.com/bluenviron/gortsplib/v4/pkg/conn"
	"github.com/bluenviron/gortsplib/v4/pkg/format"
	"github.com/pion/rtp"
)

// Two black 64x48 frames encoded with x264 baseline, in firmware Annex B format.
var (
	sps       = []byte{0x67, 0x42, 0xc0, 0x0a, 0xda, 0x11, 0xec, 0x04, 0x40, 0, 0, 3, 0, 0x40, 0, 0, 7, 0xa3, 0xc4, 0x89, 0xa8}
	pps       = []byte{0x68, 0xce, 0x0f, 0xc8}
	idr       = []byte{0x65, 0x88, 0x84, 0x3a, 0x26, 0x28, 0, 9, 2, 0xc9, 0xc9, 0xc9, 0xd7, 0x5d, 0x75, 0xd7, 0x5d, 0x75, 0xe0}
	predicted = []byte{0x41, 0x9a, 0x20, 0x11, 0xa1, 0xb0}
)

func firmwareFrame(ts uint32, units ...[]byte) []byte {
	data := make([]byte, 16)
	for _, unit := range units {
		data = append(data, 0, 0, 0, 1)
		data = append(data, unit...)
	}
	binary.LittleEndian.PutUint32(data, uint32(len(data)-16))
	binary.LittleEndian.PutUint32(data[4:], ts)
	return data
}

func TestEncoderShortReads(t *testing.T) {
	frame := firmwareFrame(42, predicted)
	units, ts, err := readAccessUnit(iotest.OneByteReader(bytes.NewReader(frame)))
	if err != nil || ts != 42 || len(units) != 1 || !bytes.Equal(units[0], predicted) {
		t.Fatalf("fragmented frame: %x %d %v", units, ts, err)
	}
	for _, n := range []int{1, 15, 16, len(frame) - 1} {
		if _, _, err := readAccessUnit(bytes.NewReader(frame[:n])); !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			t.Errorf("truncated at %d: %v", n, err)
		}
	}
}

type streamRig struct {
	feed   videoFeed
	server *gortsplib.Server
	url    *base.URL
}

func newStreamRig(t *testing.T) *streamRig {
	t.Helper()
	return startStreamRig(t, nil)
}

func startStreamRig(t *testing.T, configure func(*gortsplib.Server)) *streamRig {
	t.Helper()
	ln, err := listenRTSP("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rig := &streamRig{}
	rig.url, err = base.ParseURL("rtsp://" + ln.Addr().String() + "/stream1")
	if err != nil {
		t.Fatal(err)
	}
	rig.server = &gortsplib.Server{Handler: &rig.feed, RTSPAddress: ln.Addr().String(),
		Listen: func(string, string) (net.Listener, error) { return ln, nil }}
	if configure != nil {
		configure(rig.server)
	}
	if err := rig.server.Start(); err != nil {
		ln.Close()
		t.Fatal(err)
	}
	t.Cleanup(rig.server.Close)
	return rig
}

func (r *streamRig) encoder(t *testing.T, timeout time.Duration) (net.Conn, <-chan error) {
	t.Helper()
	input, writer := net.Pipe()
	done := make(chan error, 1)
	go func() { defer close(done); defer input.Close(); done <- r.feed.publish(r.server, input, timeout) }()
	t.Cleanup(func() { writer.Close(); <-done })
	if err := writer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var index [4]byte
	if _, err := io.ReadFull(writer, index[:]); err != nil || index != [4]byte{} {
		t.Fatalf("stream index %v: %v", index, err)
	}
	if _, err := writer.Write([]byte{0, 0, 64, 0, 48, 0}); err != nil {
		t.Fatal(err)
	}
	return writer, done
}

func sendFrame(t *testing.T, conn net.Conn, ts uint32, units ...[]byte) {
	t.Helper()
	if _, err := conn.Write(firmwareFrame(ts, units...)); err != nil {
		t.Fatal(err)
	}
}

func (r *streamRig) client(t *testing.T) *gortsplib.Client {
	t.Helper()
	tcp := gortsplib.TransportTCP
	c := &gortsplib.Client{Transport: &tcp, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second}
	if err := c.Start(r.url.Scheme, r.url.Host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func (r *streamRig) unavailable(t *testing.T) {
	t.Helper()
	c := r.client(t)
	_, resp, err := c.Describe(r.url)
	if err == nil || resp == nil || resp.StatusCode != base.StatusServiceUnavailable {
		t.Fatalf("DESCRIBE before ready: %v %v", resp, err)
	}
	c.Close()
}

func (r *streamRig) viewer(t *testing.T) (*gortsplib.Client, <-chan *rtp.Packet) {
	t.Helper()
	c := r.client(t)
	packets := make(chan *rtp.Packet, 8)
	r.play(t, c, func(p *rtp.Packet) { packets <- p.Clone() })
	return c, packets
}

func (r *streamRig) play(t *testing.T, c *gortsplib.Client, receive func(*rtp.Packet)) {
	t.Helper()
	desc, _, err := c.Describe(r.url)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.SetupAll(desc.BaseURL, desc.Medias); err != nil {
		t.Fatal(err)
	}
	media := desc.Medias[0]
	c.OnPacketRTP(media, media.Formats[0], receive)
	if _, err = c.Play(nil); err != nil {
		t.Fatal(err)
	}
}

func expectPicture(t *testing.T, ch <-chan *rtp.Packet, want uint32) {
	t.Helper()
	select {
	case packet := <-ch:
		if packet.Timestamp != want || !packet.Marker || !bytes.Equal(packet.Payload, predicted) {
			t.Fatalf("RTP picture: timestamp %d (want %d), marker %t, payload %x", packet.Timestamp, want, packet.Marker, packet.Payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no RTP packet")
	}
}

// Begin the next picture before subscribing. net.Pipe only acknowledges its
// first byte once the publisher has finished publishing the previous frame.
// Hold back the rest until both viewers have completed PLAY.
func pendingPicture(t *testing.T, conn net.Conn, ts uint32) func() {
	t.Helper()
	frame := firmwareFrame(ts, predicted)
	if _, err := conn.Write(frame[:1]); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := conn.Write(frame[1:]); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPublishedStreamAcrossRolloverAndRecovery(t *testing.T) {
	const wrap = 1 << 30
	const step = 6006
	r := newStreamRig(t)
	in, done := r.encoder(t, 5*time.Second)
	r.unavailable(t)
	sendFrame(t, in, 0, idr)
	sendFrame(t, in, 0, sps, pps)
	sendFrame(t, in, 0, predicted)
	// Each new firmware read is a barrier: the previous frame has been handled.
	sendFrame(t, in, 0, predicted)
	r.unavailable(t)
	sendFrame(t, in, wrap-3*step, idr)
	sendFrame(t, in, wrap-2*step, predicted)
	finish := pendingPicture(t, in, wrap-step)
	first, a := r.viewer(t)
	_, b := r.viewer(t)
	finish()
	expectPicture(t, a, wrap-step)
	expectPicture(t, b, wrap-step)
	sendFrame(t, in, 0, predicted)
	expectPicture(t, a, wrap)
	expectPicture(t, b, wrap)
	first.Close()
	sendFrame(t, in, step, predicted)
	expectPicture(t, b, wrap+step)
	in.Close()
	// Closing a pipe during the deadline update returns ErrClosedPipe.
	// A close during the subsequent Read returns EOF.
	if err := <-done; !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("encoder disconnect: %v", err)
	}
	r.unavailable(t)
	next, _ := r.encoder(t, 5*time.Second)
	sendFrame(t, next, 42, sps, pps, idr)
	sendFrame(t, next, 42+step, predicted)
	finish = pendingPicture(t, next, 42+2*step)
	_, after := r.viewer(t)
	finish()
	expectPicture(t, after, 42+2*step)
}

func TestKeyframeRequiresBothParameterSets(t *testing.T) {
	for name, param := range map[string][]byte{"SPS only": sps, "PPS only": pps} {
		t.Run(name, func(t *testing.T) {
			rig := newStreamRig(t)
			in, _ := rig.encoder(t, 5*time.Second)
			sendFrame(t, in, 0, param, idr)
			sendFrame(t, in, 6006, predicted)
			rig.unavailable(t)
		})
	}
}

func TestMetadataDoesNotKeepPublisherAlive(t *testing.T) {
	r := newStreamRig(t)
	in, done := r.encoder(t, 300*time.Millisecond)
	sendFrame(t, in, 10, sps, pps, idr)
	sendFrame(t, in, 20, predicted)
	// Continue emitting metadata faster than the picture timeout.
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	limit := time.After(2 * time.Second)
	for {
		select {
		case <-ticker.C:
			_, _ = in.Write(firmwareFrame(30, sps, pps))
		case err := <-done:
			var timeout net.Error
			if !(errors.As(err, &timeout) && timeout.Timeout()) && (err == nil || !strings.Contains(err.Error(), "no playable picture")) {
				t.Fatalf("unexpected publisher exit: %v", err)
			}
			r.unavailable(t)
			return
		case <-limit:
			t.Fatal("metadata kept the publisher alive")
		}
	}
}

func TestTruncatedFrameUnpublishesStream(t *testing.T) {
	for _, n := range []int{8, 18} {
		t.Run(fmt.Sprintf("%d-bytes", n), func(t *testing.T) {
			r := newStreamRig(t)
			in, done := r.encoder(t, 5*time.Second)
			sendFrame(t, in, 0, sps, pps, idr)
			sendFrame(t, in, 6006, predicted)
			_, packets := r.viewer(t)
			sendFrame(t, in, 12012, predicted)
			expectPicture(t, packets, 12012)
			if _, err := in.Write(firmwareFrame(18018, predicted)[:n]); err != nil {
				t.Fatal(err)
			}
			in.Close()
			if err := <-done; !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("expected truncated frame: %v", err)
			}
			r.unavailable(t)
		})
	}
}

// Observe the session close while the slow client's read callback is paused.
type viewerCloseObserver struct {
	*videoFeed
	closed chan *rtspViewer
}

func (h *viewerCloseObserver) OnPlay(c *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	socket := c.Conn.NetConn().(*rtspConn).Conn.(*net.TCPConn)
	if err := socket.SetWriteBuffer(4096); err != nil {
		return &base.Response{StatusCode: base.StatusInternalServerError}, err
	}
	return h.videoFeed.OnPlay(c)
}

func (h *viewerCloseObserver) OnSessionClose(c *gortsplib.ServerHandlerOnSessionCloseCtx) {
	h.videoFeed.OnSessionClose(c)
	h.closed <- c.Session.UserData().(*rtspViewer)
}

func TestStalledTCPViewerDoesNotInterruptPeer(t *testing.T) {
	var logs bytes.Buffer
	oldLog := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(oldLog) })

	closed := make(chan *rtspViewer, 4)
	r := startStreamRig(t, func(s *gortsplib.Server) {
		s.WriteQueueSize = 8
		s.WriteTimeout = 500 * time.Millisecond
		s.Handler = &viewerCloseObserver{s.Handler.(*videoFeed), closed}
	})
	in, _ := r.encoder(t, 5*time.Second)
	sendFrame(t, in, 0, sps, pps, idr)
	sendFrame(t, in, 1, predicted)
	tcp := gortsplib.TransportTCP
	var slowPeer string
	slow := &gortsplib.Client{Transport: &tcp, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if err := conn.(*net.TCPConn).SetReadBuffer(4096); err != nil {
			conn.Close()
			return nil, err
		}
		slowPeer = conn.LocalAddr().String()
		return conn, nil
	}}
	if err := slow.Start(r.url.Scheme, r.url.Host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(slow.Close)
	resume := make(chan struct{})
	t.Cleanup(func() { close(resume) })
	r.play(t, slow, func(*rtp.Packet) { <-resume })
	normal, packets := r.viewer(t)

	payload := bytes.Repeat([]byte{0x41}, 1200)
	var lost *rtspViewer
	deadline := time.Now().Add(4 * time.Second)
	for ts := uint32(6006); lost == nil && time.Now().Before(deadline); ts += 6006 {
		sendFrame(t, in, ts, payload)
		select {
		case p := <-packets:
			if p.Timestamp != ts || !bytes.Equal(p.Payload, payload) {
				t.Fatalf("healthy viewer lost a picture at timestamp %d", ts)
			}
		case <-time.After(time.Second):
			t.Fatal("healthy viewer stalled")
		}
		select {
		case lost = <-closed:
		default:
		}
	}
	if lost == nil || lost.peer != slowPeer || lost.queueDrops.Load() == 0 {
		t.Fatalf("expected queue drops and closure for stalled peer %s, got %+v", slowPeer, lost)
	}
	_, reconnected := r.viewer(t)
	sendFrame(t, in, 500000000, predicted)
	expectPicture(t, packets, 500000000)
	expectPicture(t, reconnected, 500000000)
	normal.Close()
	var healthy *rtspViewer
	select {
	case healthy = <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("healthy viewer session did not close")
	}
	if healthy.id == lost.id || healthy.queueDrops.Load() != 0 {
		t.Fatalf("unexpected healthy viewer totals: id=%d drops=%d", healthy.id, healthy.queueDrops.Load())
	}
	r.server.Close() // wait for both connection-close callbacks before reading the log
	for _, want := range []string{
		fmt.Sprintf("viewer=%d peer=%s queue_drops_total=1 ", lost.id, slowPeer),
		fmt.Sprintf("viewer=%d peer=%s closed: queue_drops_total=%d ", lost.id, slowPeer, lost.queueDrops.Load()),
		"peer=" + slowPeer + " closed: first_write_error=",
		"i/o timeout",
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("missing %q in logs:\n%s", want, logs.String())
		}
	}
}

func TestSeparatePlayConnectionClosesSessionOnEOF(t *testing.T) {
	closed := make(chan *rtspViewer, 1)
	r := startStreamRig(t, func(s *gortsplib.Server) {
		s.Handler = &viewerCloseObserver{s.Handler.(*videoFeed), closed}
	})
	in, _ := r.encoder(t, 5*time.Second)
	sendFrame(t, in, 0, sps, pps, idr)
	sendFrame(t, in, 1, predicted)
	control := r.client(t)
	desc, _, err := control.Describe(r.url)
	if err != nil {
		t.Fatal(err)
	}
	setup, err := control.Setup(desc.BaseURL, desc.Medias[0], 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	socket, err := net.DialTimeout("tcp", r.url.Host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := socket.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	play := conn.NewConn(socket)
	if err := play.WriteRequest(&base.Request{Method: base.Play, URL: desc.BaseURL,
		Header: base.Header{"CSeq": {"1"}, "Session": setup.Header["Session"]}}); err != nil {
		t.Fatal(err)
	}
	response, err := play.ReadResponse()
	if err != nil || response.StatusCode != base.StatusOK {
		t.Fatalf("PLAY: %v, %v", response, err)
	}

	// The SETUP connection is still open when the media socket disappears.
	socket.Close()
	select {
	case viewer := <-closed:
		if viewer.peer != socket.LocalAddr().String() || viewer.tcp.writeErr != nil {
			t.Fatalf("unexpected close for peer %s: %v", viewer.peer, viewer.tcp.writeErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lost PLAY connection left the session active")
	}
}

func TestRTSPListenerFailureInterruptsEncoder(t *testing.T) {
	var listener net.Listener
	rig := startStreamRig(t, func(s *gortsplib.Server) {
		listen := s.Listen
		s.Listen = func(network, address string) (net.Listener, error) {
			var err error
			listener, err = listen(network, address)
			return listener, err
		}
	})
	input, writer := net.Pipe()
	defer writer.Close()
	defer input.Close()
	done := make(chan error, 1)
	go func() { done <- rig.feed.serveEncoder(rig.server, input, 10*time.Second) }()
	writer.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(writer, make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(make([]byte, 6)); err != nil {
		t.Fatal(err)
	}
	sendFrame(t, writer, 0, sps, pps, idr)
	sendFrame(t, writer, 1, predicted)
	listener.Close()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "RTSP server stopped") {
			t.Fatalf("listener failure lost: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("publisher outlived listener")
	}
}

func TestFrozenPicturesDoNotResetWatchdog(t *testing.T) {
	rig := newStreamRig(t)
	input, done := rig.encoder(t, 250*time.Millisecond)
	sendFrame(t, input, 100, sps, pps, idr)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	limit := time.After(2 * time.Second)
	for {
		select {
		case <-tick.C:
			_, _ = input.Write(firmwareFrame(100, predicted))
		case err := <-done:
			if err == nil {
				t.Fatal("missing watchdog error")
			}
			return
		case <-limit:
			t.Fatal("fixed timestamp kept encoder alive")
		}
	}
}

func TestParameterChangeUpdatesDescribe(t *testing.T) {
	rig := newStreamRig(t)
	input, _ := rig.encoder(t, 3*time.Second)
	sendFrame(t, input, 100, sps, pps, idr)
	updated := append([]byte(nil), pps...)
	updated[0] = 0x48
	sendFrame(t, input, 200, sps, updated, idr)
	sendFrame(t, input, 300, predicted)
	desc, _, err := rig.client(t).Describe(rig.url)
	if err != nil {
		t.Fatal(err)
	}
	_, got := desc.Medias[0].Formats[0].(*format.H264).SafeParams()
	if !bytes.Equal(got, updated) {
		t.Fatalf("stale PPS: %x", got)
	}
}

func TestConcurrentUDPSetupFromSameHost(t *testing.T) {
	udp := gortsplib.TransportUDP
	concurrentSetup(t, "", 3*time.Second, udp, udp, udp, udp)
}

func TestSlowGStreamerSetupDoesNotBlockOtherViewers(t *testing.T) {
	// The pinned server deliberately waits one second for each GStreamer SETUP.
	// These clients must be able to wait concurrently.
	concurrentSetup(t, "GStreamer/1.26", 1700*time.Millisecond,
		gortsplib.TransportTCP, gortsplib.TransportTCP, gortsplib.TransportUDP)
}

func concurrentSetup(t *testing.T, agent string, timeout time.Duration, transports ...gortsplib.Transport) {
	t.Helper()
	rig := startStreamRig(t, func(s *gortsplib.Server) {
		s.UDPRTPAddress = "127.0.0.1:8000"
		s.UDPRTCPAddress = "127.0.0.1:8001"
		s.ListenPacket = func(_, _ string) (net.PacketConn, error) { return net.ListenPacket("udp4", "127.0.0.1:0") }
	})
	input, _ := rig.encoder(t, 5*time.Second)
	sendFrame(t, input, 100, sps, pps, idr)
	sendFrame(t, input, 200, predicted)
	start := make(chan struct{})
	results := make(chan error, len(transports))
	for i := range transports {
		c := &gortsplib.Client{UserAgent: agent, Transport: &transports[i], ReadTimeout: timeout, WriteTimeout: 3 * time.Second}
		if err := c.Start(rig.url.Scheme, rig.url.Host); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		desc, _, err := c.Describe(rig.url)
		if err != nil {
			t.Fatal(err)
		}
		go func() { <-start; results <- c.SetupAll(desc.BaseURL, desc.Medias) }()
	}
	close(start)
	for i := 0; i < cap(results); i++ {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}
