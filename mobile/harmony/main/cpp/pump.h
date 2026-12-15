#pragma once

#include <atomic>
#include <thread>

// The VPN service owns the original descriptor. The pump owns only a
// duplicate; neither thread holds a JS object or calls ArkTS.
class PacketPump final {
public:
    PacketPump() = default;
    ~PacketPump() { Stop(); }
    PacketPump(const PacketPump &) = delete;
    PacketPump &operator=(const PacketPump &) = delete;

    // Start and Stop are serialized by the extension's control thread.
    bool Start(int tunFd);
    void Stop();
    bool Alive() const { return running_.load(); }

private:
    std::atomic<bool> running_{false};
    int fd_ = -1;
    std::thread toMesh_;
    std::thread fromMesh_;
    void SendLoop();
    void ReceiveLoop();
};
