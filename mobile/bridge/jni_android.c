// Compiled into the private Android library only. No global JNI references.
#include <jni.h>
#include <stdlib.h>
#include "_cgo_export.h"
#define JNI(name) JNIEXPORT jint JNICALL Java_hk_frp_mobile_Core_##name
JNI(open)(JNIEnv *env, jclass cl, jstring path) {
    const char *dir = (*env)->GetStringUTFChars(env, path, NULL);
    if (!dir) return -1;
    int rc = MeshOpen((char *)dir);
    (*env)->ReleaseStringUTFChars(env, path, dir);
    return rc;
}
JNI(enroll)(JNIEnv *env, jclass cl, jstring host, jstring code, jstring pin) {
    const char *h = (*env)->GetStringUTFChars(env, host, NULL);
    const char *c = h ? (*env)->GetStringUTFChars(env, code, NULL) : NULL;
    const char *p = c ? (*env)->GetStringUTFChars(env, pin, NULL) : NULL;
    int rc = p ? MeshEnroll((char *)h, (char *)c, (char *)p, "Android") : -1;
    if (p) (*env)->ReleaseStringUTFChars(env, pin, p);
    if (c) (*env)->ReleaseStringUTFChars(env, code, c);
    if (h) (*env)->ReleaseStringUTFChars(env, host, h);
    return rc;
}
JNI(start)(JNIEnv *env, jclass cl) { return MeshStart(); }
JNIEXPORT void JNICALL Java_hk_frp_mobile_Core_stop(JNIEnv *env, jclass cl) { MeshStop(); }
JNIEXPORT jstring JNICALL Java_hk_frp_mobile_Core_status(JNIEnv *env, jclass cl) {
    char *s = MeshStatus();
    jstring json = (*env)->NewStringUTF(env, s);
    free(s);
    return json;
}
JNI(write)(JNIEnv *env, jclass cl, jbyteArray a, jint n) {
    if (n < 20 || n > 65535 || n > (*env)->GetArrayLength(env, a)) return -1;
    jbyte *buf = (*env)->GetByteArrayElements(env, a, NULL);
    if (!buf) return -1;
    int rc = MeshWrite(buf, n);
    (*env)->ReleaseByteArrayElements(env, a, buf, JNI_ABORT);
    return rc;
}
JNI(read)(JNIEnv *env, jclass cl, jbyteArray a) {
    unsigned char packet[65535];
    int cap = (*env)->GetArrayLength(env, a);
    int rc = MeshRead(packet, cap, 200);
    if (rc > 0) (*env)->SetByteArrayRegion(env, a, 0, rc, (const jbyte *)packet);
    return rc;
}
