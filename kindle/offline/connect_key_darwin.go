//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <stdlib.h>
static OSStatus credential(int op, const char *id, const char *secret, int len, CFDataRef *out) {
 CFMutableDictionaryRef q=CFDictionaryCreateMutable(NULL,0,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
 CFStringRef account=CFStringCreateWithCString(NULL,id,kCFStringEncodingUTF8);
 CFDictionarySetValue(q,kSecClass,kSecClassGenericPassword);
 CFDictionarySetValue(q,kSecAttrService,CFSTR("org.pixelcompanion.offline-pilot.connect"));
 CFDictionarySetValue(q,kSecAttrAccount,account);
 CFRelease(account);
 OSStatus status;
 if(op==1){
   CFDataRef value=CFDataCreate(NULL,(const UInt8*)secret,len);
   CFDictionarySetValue(q,kSecValueData,value);
   status=SecItemAdd(q,NULL);
   if(status==errSecDuplicateItem){
     CFDictionaryRemoveValue(q,kSecValueData);
     CFMutableDictionaryRef changes=CFDictionaryCreateMutable(NULL,0,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
     CFDictionarySetValue(changes,kSecValueData,value);
     status=SecItemUpdate(q,changes);
     CFRelease(changes);
   }
   CFRelease(value);
 } else if(op==2){
   status=SecItemDelete(q);
   if(status==errSecItemNotFound)status=errSecSuccess;
 } else {
   CFDictionarySetValue(q,kSecReturnData,kCFBooleanTrue);
   status=SecItemCopyMatching(q,(CFTypeRef*)out);
 }
 CFRelease(q);
 return status;
}
*/
import "C"
import "unsafe"

func connectorKey(action, id, value string) (string, error) {
	key, v := C.CString(id), C.CString(value)
	defer C.free(unsafe.Pointer(key))
	defer C.free(unsafe.Pointer(v))
	var out C.CFDataRef
	op := map[string]C.int{"get": 0, "put": 1, "delete": 2}[action]
	if C.credential(op, key, v, C.int(len(value)), &out) != 0 {
		return "", errConnect
	}
	if op != 0 {
		return "", nil
	}
	defer C.CFRelease(C.CFTypeRef(out))
	return C.GoStringN((*C.char)(unsafe.Pointer(C.CFDataGetBytePtr(out))), C.int(C.CFDataGetLength(out))), nil
}
