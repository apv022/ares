//go:build android && cgo

#include <jni.h>
#include "_cgo_export.h"

JNIEXPORT jstring JNICALL Java_io_solarae_ares_MainActivity_startAres(JNIEnv *env, jclass cls, jstring path, jstring api, jstring token) {
    const char *dir = (*env)->GetStringUTFChars(env, path, 0);
    if (!dir) return 0;
    const char *api_url = (*env)->GetStringUTFChars(env, api, 0);
    const char *app_token = (*env)->GetStringUTFChars(env, token, 0);
    char *url = api_url && app_token ? aresStart((char *)dir, (char *)api_url, (char *)app_token) : 0;
    if (app_token) (*env)->ReleaseStringUTFChars(env, token, app_token);
    if (api_url) (*env)->ReleaseStringUTFChars(env, api, api_url);
    (*env)->ReleaseStringUTFChars(env, path, dir);
    if (!url) return 0;
    jstring result = (*env)->NewStringUTF(env, url);
    aresFree(url);
    return result;
}

JNIEXPORT jint JNICALL Java_io_solarae_ares_MainActivity_copyOffline(JNIEnv *env, jclass cls, jstring dir, jstring hashes) {
    const char *d = (*env)->GetStringUTFChars(env, dir, 0);
    if (!d) return -1;
    const char *h = (*env)->GetStringUTFChars(env, hashes, 0);
    int count = h ? aresOffline((char *)d, (char *)h) : -1;
    if (h) (*env)->ReleaseStringUTFChars(env, hashes, h);
    (*env)->ReleaseStringUTFChars(env, dir, d);
    return count;
}

JNIEXPORT jstring JNICALL Java_io_solarae_ares_MainActivity_startLocal(JNIEnv *env, jclass cls, jstring dir, jstring library, jstring native_dir, jstring home) {
    const char *d = (*env)->GetStringUTFChars(env, dir, 0);
    const char *l = (*env)->GetStringUTFChars(env, library, 0);
    const char *n = (*env)->GetStringUTFChars(env, native_dir, 0);
    const char *h = (*env)->GetStringUTFChars(env, home, 0);
    char *url = d && l && n && h ? aresStartLocal((char *)d, (char *)l, (char *)n, (char *)h) : 0;
    if (h) (*env)->ReleaseStringUTFChars(env, home, h);
    if (n) (*env)->ReleaseStringUTFChars(env, native_dir, n);
    if (l) (*env)->ReleaseStringUTFChars(env, library, l);
    if (d) (*env)->ReleaseStringUTFChars(env, dir, d);
    if (!url) return 0;
    jstring result = (*env)->NewStringUTF(env, url);
    aresFree(url);
    return result;
}

JNIEXPORT jstring JNICALL Java_io_solarae_ares_MainActivity_helperVersion(JNIEnv *env, jclass cls) {
    char *v = aresHelperVersion();
    if (!v) return 0;
    jstring result = (*env)->NewStringUTF(env, v);
    aresFree(v);
    return result;
}

JNIEXPORT jstring JNICALL Java_io_solarae_ares_MainActivity_helperTLS(JNIEnv *env, jclass cls) {
    char *v = aresHelperTLS();
    if (!v) return 0;
    jstring result = (*env)->NewStringUTF(env, v);
    aresFree(v);
    return result;
}

JNIEXPORT jstring JNICALL Java_io_solarae_ares_MainActivity_helperJS(JNIEnv *env, jclass cls) {
    char *v = aresHelperJS();
    if (!v) return 0;
    jstring result = (*env)->NewStringUTF(env, v);
    aresFree(v);
    return result;
}
