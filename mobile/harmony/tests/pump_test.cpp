#include "pump.h"
#include "libfrphk_core.h"

#include <array>
#include <cassert>
#include <chrono>
#include <cstring>
#include <poll.h>
#include <sys/socket.h>
#include <unistd.h>

// Datagram socket pairs preserve the TUN's one-packet-per-read boundary.
// One side is the mock NIC, the other side substitutes only the Go ABI.
static int peer[2];

extern "C" int MeshWrite(void *packet, int size)
{
    return static_cast<int>(send(peer[0], packet, static_cast<size_t>(size), 0));
}

extern "C" int MeshRead(void *packet, int capacity, int timeout)
{
    pollfd p{peer[0], POLLIN, 0};
    const int ready = poll(&p, 1, timeout);
    if (ready <= 0) return ready;
    return static_cast<int>(recv(peer[0], packet, static_cast<size_t>(capacity), 0));
}

static void RoundTrip(int from, int to, unsigned char marker)
{
    std::array<unsigned char, 1500> sent{}, got{};
    sent[0] = 0x45;
    sent[1499] = marker;
    assert(send(from, sent.data(), sent.size(), 0) == static_cast<ssize_t>(sent.size()));
    pollfd p{to, POLLIN, 0};
    assert(poll(&p, 1, 2000) == 1);
    assert(recv(to, got.data(), got.size(), 0) == static_cast<ssize_t>(got.size()));
    assert(sent == got);
}

int main()
{
    int nic[2];
    assert(socketpair(AF_UNIX, SOCK_DGRAM, 0, nic) == 0);
    assert(socketpair(AF_UNIX, SOCK_DGRAM, 0, peer) == 0);
    PacketPump pump;
    assert(!pump.Start(-1));
    for (int run = 0; run < 2; run++) {
        assert(pump.Start(nic[0]));
        assert(!pump.Start(nic[0]));
        for (int i = 1; i <= 32; ++i) {
            RoundTrip(nic[1], peer[1], static_cast<unsigned char>(i));
            RoundTrip(peer[1], nic[1], static_cast<unsigned char>(i + 32));
        }
        const auto start = std::chrono::steady_clock::now();
        pump.Stop();
        pump.Stop();
        assert(!pump.Alive());
        assert(std::chrono::steady_clock::now() - start < std::chrono::seconds(2));
    }
    for (int fd : {nic[0], nic[1], peer[0], peer[1]}) close(fd);
}
