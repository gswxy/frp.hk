export function enroll(filesDir: string, server: string, token: string, pin: string, name: string): Promise<boolean>;
export function start(filesDir: string): boolean;
export function status(): string;
export function attach(tunFd: number): boolean;
export function alive(): boolean;
export function stop(): void;
