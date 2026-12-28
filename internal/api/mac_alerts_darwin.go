//go:build darwin && cgo

package api

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>

// Use the same preference domain as the signed menu app. Synchronizing first
// also picks up changes made by the other process.
static int alertSync(void) {
 return CFPreferencesAppSynchronize(CFSTR("ai.redline.mac"));
}
static int alertValue(const char *name, int update) {
 CFStringRef key=CFStringCreateWithCString(NULL, name, kCFStringEncodingUTF8);
 CFStringRef app=CFSTR("ai.redline.mac");
 if (update>=0) CFPreferencesSetAppValue(key,update ? kCFBooleanTrue : kCFBooleanFalse,app);
 Boolean valid=false;
 Boolean value=CFPreferencesGetAppBooleanValue(key,app,&valid);
 CFRelease(key);
 return valid ? value : -1;
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

func alertValue(category string, update C.int) C.int {
	key := C.CString("redline.notifications.category." + category)
	defer C.free(unsafe.Pointer(key))
	return C.alertValue(key, update)
}

const macAlertsAvailable = true

func macPreferences(category string, enabled *bool) (map[string]bool, error) {
	if C.alertSync() == 0 {
		return nil, errors.New("Could not read Mac notification preferences.")
	}
	if enabled != nil {
		var value C.int
		if *enabled {
			value = 1
		}
		alertValue(category, value)
		if C.alertSync() == 0 || alertValue(category, -1) != value {
			return nil, errors.New("Could not save this Mac notification preference.")
		}
	}
	result := make(map[string]bool, len(macAlertDefaults))
	for name, fallback := range macAlertDefaults {
		value := alertValue(name, -1)
		result[name] = value == 1 || (value < 0 && fallback)
	}
	return result, nil
}
