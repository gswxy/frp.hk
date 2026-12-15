import Darwin
import Foundation

// Only one process owns the identity at a time. Enrollment runs in the host
// and an active tunnel holds the same exclusive lock in the extension.
final class Device {
    let engine: CoreEngine
    private var descriptor: Int32

    init() throws {
        let files = FileManager.default
        guard let group = Bundle.main.object(forInfoDictionaryKey: "MeshGroup") as? String,
              let root = files.containerURL(forSecurityApplicationGroupIdentifier: group)
        else { throw TunnelFailure.stateUnavailable }
        var folder = root.appendingPathComponent("Device", isDirectory: true)
        try files.createDirectory(at: folder, withIntermediateDirectories: true, attributes: [
            .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication,
            .posixPermissions: 0o700
        ])
        var properties = URLResourceValues()
        properties.isExcludedFromBackup = true
        try folder.setResourceValues(properties)
        let lock = open(folder.appendingPathComponent("lock").path, O_CREAT | O_RDWR, 0o600)
        guard lock >= 0 else { throw TunnelFailure.stateUnavailable }
        var error: NSError?
        guard flock(lock, LOCK_EX | LOCK_NB) == 0,
              let core = CoreNew(folder.path, &error), error == nil else {
            Darwin.close(lock)
            throw TunnelFailure.stateUnavailable
        }
        descriptor = lock
        engine = core
    }

    func status() throws -> MeshStatus {
        try MeshStatus.decode(engine.status())
    }

    func close() {
        guard descriptor >= 0 else { return }
        engine.close()
        Darwin.close(descriptor)
        descriptor = -1
    }

    deinit { close() }
}
