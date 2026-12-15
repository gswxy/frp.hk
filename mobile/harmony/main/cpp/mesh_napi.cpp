// Only the installed app can load this module. No sockets, keys or tokens
// are exposed through a global IPC service or the extension's Want.
#ifdef FRPHK_HOST_TEST
#include <node_api.h>
#else
#include <napi/native_api.h>
#endif
#include "libfrphk_core.h"
#include "pump.h"

#include <cstdlib>
#include <memory>
#include <mutex>
#include <string>
#include <fcntl.h>
#include <sys/file.h>
#include <unistd.h>

namespace {
std::mutex guard;
PacketPump pump;
int lockFd = -1;
bool enrolling = false;

napi_value Boolean(napi_env env, bool value)
{
    napi_value result = nullptr;
    napi_get_boolean(env, value, &result);
    return result;
}

bool Text(napi_env env, napi_value arg, std::string &out)
{
    size_t len = 0;
    if (napi_get_value_string_utf8(env, arg, nullptr, 0, &len) != napi_ok ||
        len == 0 || len > 4096) return false;
    out.resize(len);
    size_t copied = 0;
    return napi_get_value_string_utf8(env, arg, out.data(), len + 1, &copied) == napi_ok &&
        copied == len && out.find('\0') == std::string::npos;
}

// UI and VPN extensions can be in different processes. Do not allow two
// sessions to race over a device identity in the same private directory.
bool Open(std::string &dir)
{
    if (dir.empty() || dir.front() != '/' || lockFd >= 0) return false;
    const int fd = open((dir + "/.frphk.lock").c_str(),
        O_RDWR | O_CREAT | O_CLOEXEC | O_NOFOLLOW, 0600);
    if (fd < 0) return false;
    std::string state = dir + "/frphk";
    if (flock(fd, LOCK_EX | LOCK_NB) != 0 || MeshOpen(state.data()) != 0) {
        close(fd);
        return false;
    }
    lockFd = fd;
    return true;
}

void Release()
{
    if (lockFd < 0) return;
    pump.Stop();
    MeshClose();
    close(lockFd);
    lockFd = -1;
}

struct Enrollment {
    std::string dir, server, token, pin, name;
    napi_deferred deferred{};
    napi_async_work work{};
    bool ok = false;
};

void BindWorker(napi_env, void *data)
{
    auto &task = *static_cast<Enrollment *>(data);
    if (Open(task.dir)) {
        task.ok = MeshEnroll(task.server.data(), task.token.data(),
                             task.pin.data(), task.name.data()) == 0;
        Release();
    }
    task.token.clear();
}

void BindDone(napi_env env, napi_status status, void *data)
{
    std::unique_ptr<Enrollment> task(static_cast<Enrollment *>(data));
    {
        std::lock_guard<std::mutex> hold(guard);
        enrolling = false;
    }
    napi_resolve_deferred(env, task->deferred, Boolean(env, status == napi_ok && task->ok));
    napi_delete_async_work(env, task->work);
}

napi_value Enroll(napi_env env, napi_callback_info info)
{
    napi_value args[5]{};
    size_t count = 5;
    auto task = std::make_unique<Enrollment>();
    napi_value promise = nullptr;
    if (napi_create_promise(env, &task->deferred, &promise) != napi_ok) return nullptr;
    std::lock_guard<std::mutex> hold(guard);
    napi_value label = nullptr;
    if (!enrolling && lockFd < 0 &&
        napi_get_cb_info(env, info, &count, args, nullptr, nullptr) == napi_ok && count == 5 &&
        Text(env, args[0], task->dir) && Text(env, args[1], task->server) &&
        Text(env, args[2], task->token) && Text(env, args[3], task->pin) &&
        Text(env, args[4], task->name) &&
        napi_create_string_utf8(env, "mesh enrollment", NAPI_AUTO_LENGTH, &label) == napi_ok &&
        napi_create_async_work(env, nullptr, label, BindWorker, BindDone, task.get(), &task->work) == napi_ok) {
        enrolling = true;
        if (napi_queue_async_work(env, task->work) == napi_ok) {
            task.release();
            return promise;
        }
        enrolling = false;
        napi_delete_async_work(env, task->work);
    }
    napi_resolve_deferred(env, task->deferred, Boolean(env, false));
    return promise;
}

napi_value Start(napi_env env, napi_callback_info info)
{
    std::lock_guard<std::mutex> hold(guard);
    napi_value arg{};
    size_t count = 1;
    std::string dir;
    if (enrolling || napi_get_cb_info(env, info, &count, &arg, nullptr, nullptr) != napi_ok ||
        count != 1 || !Text(env, arg, dir) || !Open(dir)) return Boolean(env, false);
    if (MeshStart() == 0) return Boolean(env, true);
    Release();
    return Boolean(env, false);
}

napi_value Status(napi_env env, napi_callback_info)
{
    std::lock_guard<std::mutex> hold(guard);
    char *json = enrolling ? nullptr : MeshStatus();
    napi_value result{};
    napi_create_string_utf8(env, json ? json : "{}", NAPI_AUTO_LENGTH, &result);
    std::free(json);
    return result;
}

napi_value Attach(napi_env env, napi_callback_info info)
{
    std::lock_guard<std::mutex> hold(guard);
    napi_value arg{};
    size_t count = 1;
    int32_t fd = -1;
    return Boolean(env, !enrolling && lockFd >= 0 &&
        napi_get_cb_info(env, info, &count, &arg, nullptr, nullptr) == napi_ok &&
        count == 1 && napi_get_value_int32(env, arg, &fd) == napi_ok && pump.Start(fd));
}

napi_value Alive(napi_env env, napi_callback_info)
{
    return Boolean(env, pump.Alive());
}

napi_value Stop(napi_env env, napi_callback_info)
{
    std::lock_guard<std::mutex> hold(guard);
    if (enrolling) {
        MeshStop();
    } else {
        Release();
    }
    napi_value result{};
    napi_get_undefined(env, &result);
    return result;
}

napi_value Init(napi_env env, napi_value exports)
{
    const napi_property_descriptor api[] = {
        {"enroll", nullptr, Enroll, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"start", nullptr, Start, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"status", nullptr, Status, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"attach", nullptr, Attach, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"alive", nullptr, Alive, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"stop", nullptr, Stop, nullptr, nullptr, nullptr, napi_default, nullptr},
    };
    if (napi_define_properties(env, exports, sizeof(api) / sizeof(api[0]), api) != napi_ok) return nullptr;
    return exports;
}
} // namespace

#ifdef FRPHK_HOST_TEST
NAPI_MODULE(frphk, Init)
#else
static napi_module module = {1, 0, nullptr, Init, "frphk", nullptr, {nullptr}};
extern "C" __attribute__((constructor)) void RegisterFrphk()
{
    napi_module_register(&module);
}
#endif
