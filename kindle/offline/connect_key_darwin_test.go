package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Compile the production helper against a fake duplicate. Never touch Keychain.
func TestDuplicateCredential(t *testing.T) {
	raw, err := os.ReadFile("connect_key_darwin.go")
	if err != nil {
		t.Fatal(err)
	}
	_, body, _ := strings.Cut(string(raw), "#include <stdlib.h>")
	body, _, _ = strings.Cut(body, "*/")
	src := `
#include <Security/Security.h>
#define SecItemAdd(q,out) errSecDuplicateItem
static OSStatus update(CFDictionaryRef q, CFDictionaryRef changes) {
 CFDataRef data=CFDictionaryGetValue(changes,kSecValueData);
 if(!CFDictionaryContainsKey(q,kSecAttrAccount)||CFDictionaryContainsKey(q,kSecValueData)||
 !data||CFDataGetLength(data)!=3||memcmp(CFDataGetBytePtr(data),"new",3))return errSecParam;
 return errSecSuccess;
}
#define SecItemUpdate update
` + body + `
int main(void){return credential(1,"test","new",3,NULL)!=errSecSuccess;}
`
	bin := filepath.Join(t.TempDir(), "duplicate")
	cc := exec.Command("clang", "-x", "c", "-", "-framework", "Security", "-framework", "CoreFoundation", "-o", bin)
	cc.Stdin = strings.NewReader(src)
	if out, err := cc.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if err := exec.Command(bin).Run(); err != nil {
		t.Fatal("duplicate was not updated", err)
	}
}
