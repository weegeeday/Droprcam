package main

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestPartialRTSPWriteClosesSocket(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	if err := client.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	socket := &rtspConn{Conn: server}
	defer socket.Close()
	if err := socket.SetWriteDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() {
		n, err := socket.Write([]byte("abcd"))
		if n != 1 {
			first <- errors.New("expected a partial write of one byte")
			return
		}
		first <- err
	}()

	var one [1]byte
	if _, err := io.ReadFull(client, one[:]); err != nil {
		t.Fatal(err)
	}
	second := make(chan error, 1)
	go func() {
		_, err := socket.Write([]byte("reply"))
		second <- err
	}()
	err := <-first
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() || err != socket.writeErr {
		t.Fatalf("first write error: %v, recorded: %v", err, socket.writeErr)
	}
	if err := <-second; err == nil {
		t.Fatal("write succeeded after partial frame")
	}
	if n, err := client.Read(one[:]); n != 0 || err != io.EOF {
		t.Fatalf("unexpected trailing data: %d bytes, %v", n, err)
	}
}

func TestCloseReasonOmitsRequestText(t *testing.T) {
	if got := rtspCloseReason(errors.New("invalid URL (private request text)")); got != "RTSP protocol error" {
		t.Fatalf("protocol close reason: %q", got)
	}
	if got := rtspCloseReason(io.EOF); got != "EOF" {
		t.Fatalf("transport close reason: %q", got)
	}
}
