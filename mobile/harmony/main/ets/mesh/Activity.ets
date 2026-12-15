import { fileIo as fs } from '@kit.CoreFileKit';

// A small sandboxed display snapshot, independent of whether the OS places
// the UI and VPN in separate processes. It never grants control of the VPN.
export class Activity {
  timestamp: number = Date.now();
  active: boolean;
  message: string;

  constructor(active: boolean, message: string) {
    this.active = active;
    this.message = message;
  }
}

const STATUS_FILE = '/frphk-vpn-status.json';

export function publish(cacheDir: string, active: boolean, message: string): void {
  const path = cacheDir + STATUS_FILE;
  const tmp = path + '.tmp';
  const file = fs.openSync(tmp, fs.OpenMode.CREATE | fs.OpenMode.WRITE_ONLY | fs.OpenMode.TRUNC);
  try {
    fs.writeSync(file.fd, JSON.stringify(new Activity(active, message)));
  } finally {
    fs.closeSync(file);
  }
  fs.renameSync(tmp, path);
}

export function latest(cacheDir: string): Activity | undefined {
  try {
    const status = JSON.parse(fs.readTextSync(cacheDir + STATUS_FILE)) as Activity;
    const age = Date.now() - status.timestamp;
    if (age >= 0 && age < 5000) return status;
  } catch {
    // The extension has not written a snapshot yet or the OS cleared its cache.
  }
  return undefined;
}
