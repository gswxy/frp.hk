package hk.frp.mobile;

final class Core {
    static { System.loadLibrary("frphk"); }
    static native int open(String dir);
    static native int enroll(String server, String token, String fingerprint);
    static native int start();
    static native void stop();
    static native String status();
    static native int write(byte[] bytes, int n);
    static native int read(byte[] packet);
}
