/* Listen only on the camera's USB gadget and hand connections to BusyBox. */
#include <arpa/inet.h>
#include <errno.h>
#include <net/if.h>
#include <poll.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/socket.h>
#include <syslog.h>
#include <unistd.h>

static int open_listener(void)
{
    const char device[] = "usb0";
    struct sockaddr_in addr = { .sin_family = AF_INET, .sin_port = htons(23) };
    int reuse = 1;
    int fd = socket(AF_INET, SOCK_STREAM, 0);
    if (fd < 0)
        return -1;

    inet_pton(AF_INET, "192.168.75.2", &addr.sin_addr);
    if (setsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE, device, sizeof(device)) == 0 &&
        setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &reuse, sizeof(reuse)) == 0 &&
        bind(fd, (struct sockaddr *)&addr, sizeof(addr)) == 0 &&
        listen(fd, 8) == 0)
        return fd;

    int error = errno;
    close(fd);
    errno = error;
    return -1;
}

static void serve_client(int listener)
{
    int client = accept(listener, NULL, NULL);
    if (client < 0) {
        if (errno != EINTR && errno != ECONNABORTED)
            syslog(LOG_ERR, "accept: %m");
        return;
    }
    pid_t pid = fork();
    if (pid == 0) {
        close(listener);
        signal(SIGCHLD, SIG_DFL);
        if (dup2(client, STDIN_FILENO) < 0 || dup2(client, STDOUT_FILENO) < 0)
            _exit(1);
        if (client > STDOUT_FILENO)
            close(client);
        execl("/usr/sbin/telnetd", "telnetd", "-i", "-l", "/bin/sh", (char *)NULL);
        syslog(LOG_ERR, "exec telnetd: %m");
        _exit(1);
    }
    if (pid < 0)
        syslog(LOG_ERR, "fork: %m");
    close(client);
}

int main(void)
{
    openlog("usb-telnet", LOG_PID, LOG_DAEMON);
    signal(SIGCHLD, SIG_IGN);
    for (;;) {
        /* Bootstrap may create usb0 late or replace it with a new interface index. */
        unsigned int index = if_nametoindex("usb0");
        if (!index) {
            sleep(2);
            continue;
        }
        int fd = open_listener();
        if (fd < 0) {
            if (errno == ENODEV || errno == EADDRNOTAVAIL) {
                sleep(2);
                continue;
            }
            syslog(LOG_ERR, "listen on usb0/192.168.75.2:23: %m");
            return EXIT_FAILURE;
        }
        syslog(LOG_INFO, "listening on usb0 at 192.168.75.2:23");
        struct pollfd listener = { .fd = fd, .events = POLLIN };
        while (if_nametoindex("usb0") == index) {
            int ready = poll(&listener, 1, 10000);
            if (ready < 0 && errno == EINTR)
                continue;
            if (ready < 0 || (listener.revents & (POLLERR | POLLHUP | POLLNVAL)))
                break;
            if (ready > 0)
                serve_client(fd);
        }
        close(fd);
    }
}
