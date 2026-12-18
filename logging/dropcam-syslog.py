"""Receive datagrams from the USB camera using systemd's listening socket."""

import os
import socket
from datetime import datetime, timezone
from logging.handlers import RotatingFileHandler
from logging import Formatter, getLogger, INFO


def main():
    if os.environ.get("LISTEN_PID") != str(os.getpid()) or os.environ.get("LISTEN_FDS") != "1":
        raise RuntimeError("expected one socket from systemd")
    archive = getLogger("dropcam")
    archive.setLevel(INFO)
    with socket.socket(fileno=3) as listener:
        output = RotatingFileHandler(
            os.path.join(os.environ["LOGS_DIRECTORY"], "camera.log"),
            maxBytes=8 * 1024 * 1024, backupCount=4, encoding="utf-8"
        )
        output.setFormatter(Formatter("%(message)s"))
        archive.addHandler(output)
        while True:
            data, peer = listener.recvfrom(65535)
            if peer[0] != "192.168.75.2":
                continue
            message = data.rstrip(b"\0\r\n").decode("utf-8", errors="replace")
            received = datetime.now(timezone.utc).isoformat(timespec="milliseconds")
            for line in message.splitlines():
                archive.info("%s %s", received, line)
                print(line)


if __name__ == "__main__":
    main()
