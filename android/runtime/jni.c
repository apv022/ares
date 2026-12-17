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
