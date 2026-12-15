#include "pump.h"
#include "libfrphk_core.h"

#include <array>
#include <cerrno>
#include <fcntl.h>
#include <poll.h>
#include <unistd.h>

namespace {
constexpr int kTimeoutMs = 100;
constexpr int kMaxPacket = 1500; // Network Kit VPN interface MTU ceiling
}

bool PacketPump::Start(int tunFd)
{
    if (fd_ >= 0 || tunFd < 0) return false;
    fd_ = fcntl(tunFd, F_DUPFD_CLOEXEC, 3);
    if (fd_ < 0) return false;
    const int flags = fcntl(fd_, F_GETFL);
    if (flags < 0 || fcntl(fd_, F_SETFL, flags | O_NONBLOCK) < 0) {
        Stop();
        return false;
    }
    running_.store(true);
    try {
        toMesh_ = std::thread(&PacketPump::SendLoop, this);
        fromMesh_ = std::thread(&PacketPump::ReceiveLoop, this);
    } catch (...) {
        Stop();
        return false;
    }
    return true;
}

void PacketPump::Stop()
{
    running_.store(false);
    if (toMesh_.joinable()) toMesh_.join();
    if (fromMesh_.joinable()) fromMesh_.join();
    if (fd_ >= 0) close(fd_);
    fd_ = -1;
}

void PacketPump::SendLoop()
{
    std::array<unsigned char, kMaxPacket + 1> packet{};
    pollfd item{fd_, POLLIN, 0};
    while (running_.load()) {
        const int ready = poll(&item, 1, kTimeoutMs);
        if (ready == 0 || (ready < 0 && errno == EINTR)) continue;
        if (ready < 0 || !(item.revents & POLLIN)) break;
        const auto n = read(fd_, packet.data(), packet.size());
        if (n < 0 && (errno == EAGAIN || errno == EINTR)) continue;
        if (n <= 0) break;
        if (n > kMaxPacket || n < 20) continue;
        // Rejected packets are counted by the core. Retrying them would
        // let one denied destination block unrelated traffic.
        if (MeshWrite(packet.data(), static_cast<int>(n)) < 0) continue;
    }
    running_.store(false);
}

void PacketPump::ReceiveLoop()
{
    std::array<unsigned char, kMaxPacket> packet{};
    while (running_.load()) {
        const int n = MeshRead(packet.data(), kMaxPacket, kTimeoutMs);
        if (n < 0) break;
        if (n == 0) continue;
        if (!running_.load()) break;
        const auto written = write(fd_, packet.data(), static_cast<size_t>(n));
        if (written < 0 && (errno == EAGAIN || errno == EINTR)) continue;
        // A virtual NIC write is one packet. Never send a partial tail as
        // a second packet.
        if (written != n) break;
    }
    running_.store(false);
}
