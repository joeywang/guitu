package main

/*
#include <jni.h>
static inline const char *chars(JNIEnv *e,jstring s){return (*e)->GetStringUTFChars(e,s,NULL);}
static inline void releaseChars(JNIEnv *e,jstring s,const char *p){(*e)->ReleaseStringUTFChars(e,s,p);}
*/
import "C"

//export Java_org_guitu_preview_Tunnel_startBridge
func Java_org_guitu_preview_Tunnel_startBridge(env *C.JNIEnv, obj C.jobject, fd C.jint, auth C.jstring) C.jboolean {
	p := C.chars(env, auth)
	if p == nil {
		return 0
	}
	defer C.releaseChars(env, auth, p)
	if start(int(fd), C.GoString(p)) {
		return 1
	}
	return 0
}

//export Java_org_guitu_preview_Tunnel_stopBridge
func Java_org_guitu_preview_Tunnel_stopBridge(env *C.JNIEnv, obj C.jobject) { stop() }
