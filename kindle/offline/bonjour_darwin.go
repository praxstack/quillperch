//go:build darwin && cgo

package main

/*
#include <dns_sd.h>
#include <stdlib.h>
#include <string.h>
#include <arpa/inet.h>
#include <poll.h>
#include <errno.h>
#define DESK_TYPE "_pixeldesk._tcp"
typedef struct {
 DNSServiceRef ref;
 int failed, count;
 char names[16][22];
 int add[16];
 char ip[16];
} session;

static int step(session *s) {
 struct pollfd p = { DNSServiceRefSockFD(s->ref), POLLIN, 0 };
 int n=poll(&p,1,80);
 if (n<0 && errno==EINTR) return 0;
 if (n<=0) return n;
 if (!(p.revents & POLLIN) || DNSServiceProcessResult(s->ref) || s->failed) return -1;
 return 1;
}
static void registered(DNSServiceRef r,DNSServiceFlags f,DNSServiceErrorType e,const char*n,const char*t,const char*d,void*ctx) {
 if(e) ((session*)ctx)->failed=1;
}
static int publish(session*s,uint32_t idx,const char*n,const char*ip) {
 unsigned char txt[19]={0};
 size_t len=strlen(ip);
 if(!len||len>15) return -1;
 txt[0]=len+3;
 memcpy(txt+1,"ip=",3);
 memcpy(txt+4,ip,len);
 return DNSServiceRegister(&s->ref,kDNSServiceFlagsNoAutoRename,idx,n,DESK_TYPE,"local.",NULL,htons(9443),len+4,txt,registered,s);
}
static void browsed(DNSServiceRef r,DNSServiceFlags f,uint32_t i,DNSServiceErrorType e,const char*n,const char*t,const char*d,void*ctx){
 session*s=ctx;
 if(e){s->failed=1;return;}
 if(s->count>=16||strcmp(d,"local.")||strlen(n)!=21||strncmp(n,"desk-",5)||strspn(n+5,"0123456789abcdef")!=16)return;
 strcpy(s->names[s->count],n);
 s->add[s->count++]=(f & kDNSServiceFlagsAdd)!=0;
}
static int browse(session*s,uint32_t idx){
 return DNSServiceBrowse(&s->ref,0,idx,DESK_TYPE,"local.",browsed,s);
}
static void resolved(DNSServiceRef r,DNSServiceFlags f,uint32_t i,DNSServiceErrorType e,const char*full,const char*host,uint16_t port,uint16_t len,const unsigned char*txt,void*ctx){
 session*s=ctx;
 if(e||ntohs(port)!=9443||len<5||len>19||txt[0]!=len-1||memcmp(txt+1,"ip=",3)||memchr(txt+4,0,len-4)){s->failed=1;return;}
 memcpy(s->ip,txt+4,len-4);
 s->ip[len-4]=0;
}
static int resolve(session*s,uint32_t idx,const char*n){
 return DNSServiceResolve(&s->ref,0,idx,n,DESK_TYPE,"local.",resolved,s);
}
static void releaseSession(session*s){
 if(s->ref)DNSServiceRefDeallocate(s->ref);
 free(s);
}
*/
import "C"

import (
	"context"
	"time"
	"unsafe"
)

const bonjourAvailable = true

func newSession() *C.session { return (*C.session)(C.calloc(1, C.sizeof_session)) }
func publishService(index uint32, name, ip string) (func(), <-chan struct{}, error) {
	n, v := C.CString(name), C.CString(ip)
	defer C.free(unsafe.Pointer(n))
	defer C.free(unsafe.Pointer(v))
	s := newSession()
	if C.publish(s, C.uint32_t(index), n, v) != 0 {
		C.free(unsafe.Pointer(s))
		return nil, nil, errPeer
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		defer C.releaseSession(s)
		for {
			select {
			case <-quit:
				return
			default:
				if C.step(s) < 0 {
					return
				}
			}
		}
	}()
	return func() { close(quit); <-done }, done, nil
}
func resolveIP(ctx context.Context, index uint32, name *C.char) string {
	s := newSession()
	if C.resolve(s, C.uint32_t(index), name) != 0 {
		C.free(unsafe.Pointer(s))
		return ""
	}
	defer C.releaseSession(s)
	deadline := time.Now().Add(time.Second)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		switch C.step(s) {
		case -1:
			return ""
		case 1:
			return C.GoString(&s.ip[0])
		}
	}
	return ""
}
func browseServices(ctx context.Context, index uint32, emit func(string, string)) {
	s := newSession()
	if C.browse(s, C.uint32_t(index)) != 0 {
		C.free(unsafe.Pointer(s))
		return
	}
	defer C.releaseSession(s)
	for ctx.Err() == nil {
		s.count = 0
		if C.step(s) < 0 {
			return
		}
		for i := 0; i < int(s.count) && ctx.Err() == nil; i++ {
			name := &s.names[i][0]
			ip := ""
			if s.add[i] != 0 {
				ip = resolveIP(ctx, index, name)
				if ip == "" {
					continue
				}
			}
			if ctx.Err() == nil {
				emit(C.GoString(name), ip)
			}
		}
	}
}
