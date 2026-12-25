package main

/*
#include <jni.h>
#include <stdlib.h>

static const char *utf(JNIEnv *env, jstring s) {
    return (*env)->GetStringUTFChars(env, s, 0);
}
static void release(JNIEnv *env, jstring s, const char *p) {
    (*env)->ReleaseStringUTFChars(env, s, p);
}
static jstring result(JNIEnv *env, const char *p) {
    return (*env)->NewStringUTF(env, p);
}
*/
import "C"

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"unsafe"
)

var androidNode struct {
	sync.Mutex
	n *Node
}

func androidString(env *C.JNIEnv, value C.jstring) string {
	p := C.utf(env, value)
	defer C.release(env, value, p)
	return C.GoString(p)
}

func androidResult(env *C.JNIEnv, values map[string]string) C.jstring {
	raw, _ := json.Marshal(values)
	p := C.CString(string(raw))
	defer C.free(unsafe.Pointer(p))
	return C.result(env, p)
}

//export Java_io_github_steenluo_lindrop_PeerService_nativeStart
func Java_io_github_steenluo_lindrop_PeerService_nativeStart(env *C.JNIEnv, _ C.jclass, dir, receive, name, ip, broadcast C.jstring) C.jstring {
	androidNode.Lock()
	defer androidNode.Unlock()
	if old := androidNode.n; old != nil {
		old.Close()
		androidNode.n = nil
	}
	stateDir := androidString(env, dir)
	initial := ""
	if _, err := os.Stat(filepath.Join(stateDir, "settings.json")); os.IsNotExist(err) {
		initial = androidString(env, name)
	}
	n, err := NewNode(stateDir, initial, androidString(env, receive))
	if err != nil {
		return androidResult(env, map[string]string{"error": err.Error()})
	}
	n.discoveryBroadcast = net.ParseIP(androidString(env, broadcast)).To4()
	if err = n.Start(androidString(env, ip), 0); err != nil {
		n.Close()
		return androidResult(env, map[string]string{"error": err.Error()})
	}
	androidNode.n = n
	return androidResult(env, map[string]string{"origin": "http://" + n.localAddr, "admin": n.admin, "addr": n.addr})
}

//export Java_io_github_steenluo_lindrop_PeerService_nativeStop
func Java_io_github_steenluo_lindrop_PeerService_nativeStop(env *C.JNIEnv, clazz C.jclass) {
	androidNode.Lock()
	defer androidNode.Unlock()
	if n := androidNode.n; n != nil {
		n.Close()
		androidNode.n = nil
	}
}

func main() {}
