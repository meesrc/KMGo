#include <ApplicationServices/ApplicationServices.h>

#include "_cgo_export.h"
#include "input_darwin.h"

// Marks events posted by ll_post_* so the tap never forwards our own input.
#define LL_MAGIC 0x4C4C4E4B

static CFMachPortRef g_tap = NULL;
static CFRunLoopSourceRef g_source = NULL;
static CFRunLoopRef g_loop = NULL;
static volatile int g_stop = 0;

int ll_trusted(int prompt) {
    const void *keys[] = {kAXTrustedCheckOptionPrompt};
    const void *vals[] = {prompt ? kCFBooleanTrue : kCFBooleanFalse};
    CFDictionaryRef opts = CFDictionaryCreate(kCFAllocatorDefault, keys, vals, 1,
                                              &kCFTypeDictionaryKeyCallBacks,
                                              &kCFTypeDictionaryValueCallBacks);
    Boolean ok = AXIsProcessTrustedWithOptions(opts);
    CFRelease(opts);
    return ok ? 1 : 0;
}

static CGEventRef tap_cb(CGEventTapProxy proxy, CGEventType type, CGEventRef ev, void *ref) {
    (void)proxy;
    (void)ref;
    // The system disables a tap whose callback was too slow; turn it back on.
    if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
        if (g_tap) CGEventTapEnable(g_tap, true);
        return ev;
    }
    if (CGEventGetIntegerValueField(ev, kCGEventSourceUserData) == LL_MAGIC) return ev;

    int kind = 0;
    int64_t a = 0, b = 0;
    double sy = 0, sx = 0;
    switch (type) {
    case kCGEventMouseMoved:
    case kCGEventLeftMouseDragged:
    case kCGEventRightMouseDragged:
    case kCGEventOtherMouseDragged:
        kind = LL_EV_MOVE;
        a = CGEventGetIntegerValueField(ev, kCGMouseEventDeltaX);
        b = CGEventGetIntegerValueField(ev, kCGMouseEventDeltaY);
        break;
    case kCGEventLeftMouseDown:
    case kCGEventRightMouseDown:
    case kCGEventOtherMouseDown:
        kind = LL_EV_BUTTON_DOWN;
        a = CGEventGetIntegerValueField(ev, kCGMouseEventButtonNumber);
        break;
    case kCGEventLeftMouseUp:
    case kCGEventRightMouseUp:
    case kCGEventOtherMouseUp:
        kind = LL_EV_BUTTON_UP;
        a = CGEventGetIntegerValueField(ev, kCGMouseEventButtonNumber);
        break;
    case kCGEventKeyDown:
        kind = LL_EV_KEY_DOWN;
        a = CGEventGetIntegerValueField(ev, kCGKeyboardEventKeycode);
        break;
    case kCGEventKeyUp:
        kind = LL_EV_KEY_UP;
        a = CGEventGetIntegerValueField(ev, kCGKeyboardEventKeycode);
        break;
    case kCGEventFlagsChanged:
        kind = LL_EV_FLAGS;
        a = CGEventGetIntegerValueField(ev, kCGKeyboardEventKeycode);
        break;
    case kCGEventScrollWheel:
        kind = LL_EV_SCROLL;
        sy = CGEventGetDoubleValueField(ev, kCGScrollWheelEventFixedPtDeltaAxis1);
        sx = CGEventGetDoubleValueField(ev, kCGScrollWheelEventFixedPtDeltaAxis2);
        break;
    default:
        return ev;
    }
    CGPoint p = CGEventGetLocation(ev);
    int swallow = goTapEvent(kind, p.x, p.y, a, b, sy, sx, (uint64_t)CGEventGetFlags(ev));
    return swallow ? NULL : ev;
}

int ll_tap_create(void) {
    CGEventMask mask =
        CGEventMaskBit(kCGEventMouseMoved) | CGEventMaskBit(kCGEventLeftMouseDragged) |
        CGEventMaskBit(kCGEventRightMouseDragged) | CGEventMaskBit(kCGEventOtherMouseDragged) |
        CGEventMaskBit(kCGEventLeftMouseDown) | CGEventMaskBit(kCGEventLeftMouseUp) |
        CGEventMaskBit(kCGEventRightMouseDown) | CGEventMaskBit(kCGEventRightMouseUp) |
        CGEventMaskBit(kCGEventOtherMouseDown) | CGEventMaskBit(kCGEventOtherMouseUp) |
        CGEventMaskBit(kCGEventScrollWheel) | CGEventMaskBit(kCGEventKeyDown) |
        CGEventMaskBit(kCGEventKeyUp) | CGEventMaskBit(kCGEventFlagsChanged);
    g_stop = 0;
    g_tap = CGEventTapCreate(kCGSessionEventTap, kCGHeadInsertEventTap, kCGEventTapOptionDefault,
                             mask, tap_cb, NULL);
    if (!g_tap) return 1; // no Accessibility / Input Monitoring permission
    g_source = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, g_tap, 0);
    g_loop = CFRunLoopGetCurrent();
    CFRetain(g_loop);
    CFRunLoopAddSource(g_loop, g_source, kCFRunLoopCommonModes);
    CGEventTapEnable(g_tap, true);
    return 0;
}

void ll_tap_run(void) {
    // Bounded slices so a stop requested before the loop started is noticed.
    while (!g_stop) CFRunLoopRunInMode(kCFRunLoopDefaultMode, 0.25, false);
    if (g_tap) {
        CGEventTapEnable(g_tap, false);
        CFRunLoopRemoveSource(g_loop, g_source, kCFRunLoopCommonModes);
        CFMachPortInvalidate(g_tap);
        CFRelease(g_source);
        CFRelease(g_tap);
        CFRelease(g_loop);
        g_tap = NULL;
        g_source = NULL;
        g_loop = NULL;
    }
}

void ll_tap_stop(void) {
    g_stop = 1;
    CFRunLoopRef loop = g_loop;
    if (loop) CFRunLoopStop(loop);
}

void ll_bounds(double *x, double *y, double *w, double *h) {
    CGRect r = CGDisplayBounds(CGMainDisplayID());
    CGDirectDisplayID ids[16];
    uint32_t n = 0;
    if (CGGetActiveDisplayList(16, ids, &n) == kCGErrorSuccess) {
        for (uint32_t i = 0; i < n; i++) r = CGRectUnion(r, CGDisplayBounds(ids[i]));
    }
    *x = r.origin.x;
    *y = r.origin.y;
    *w = r.size.width;
    *h = r.size.height;
}

void ll_main_center(double *x, double *y) {
    CGRect r = CGDisplayBounds(CGMainDisplayID());
    *x = CGRectGetMidX(r);
    *y = CGRectGetMidY(r);
}

void ll_cursor_pos(double *x, double *y) {
    CGEventRef e = CGEventCreate(NULL);
    CGPoint p = CGEventGetLocation(e);
    CFRelease(e);
    *x = p.x;
    *y = p.y;
}

void ll_warp(double x, double y) {
    CGWarpMouseCursorPosition(CGPointMake(x, y));
    // Cancels the short event suppression that follows a warp.
    CGAssociateMouseAndMouseCursorPosition(true);
}

static CGEventSourceRef event_source(void) {
    static CGEventSourceRef src = NULL;
    if (!src) src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    return src;
}

static void post(CGEventRef ev) {
    CGEventSetIntegerValueField(ev, kCGEventSourceUserData, LL_MAGIC);
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
}

#define LL_MOD_MASK                                                                         \
    (kCGEventFlagMaskShift | kCGEventFlagMaskControl | kCGEventFlagMaskAlternate |          \
     kCGEventFlagMaskCommand | kCGEventFlagMaskAlphaShift)

static void set_mods(CGEventRef ev, uint64_t flags) {
    CGEventFlags f = CGEventGetFlags(ev);
    f = (f & ~(CGEventFlags)LL_MOD_MASK) | ((CGEventFlags)flags & LL_MOD_MASK);
    CGEventSetFlags(ev, f);
}

void ll_post_mouse(int kind, double x, double y, int button, int clicks, uint64_t flags) {
    CGEventType type;
    CGMouseButton mb = button < 0 ? kCGMouseButtonLeft : (CGMouseButton)button;
    if (kind == LL_MOUSE_MOVE) {
        // While a button is held, apps expect "dragged" instead of "moved".
        if (button < 0) type = kCGEventMouseMoved;
        else if (button == 0) type = kCGEventLeftMouseDragged;
        else if (button == 1) type = kCGEventRightMouseDragged;
        else type = kCGEventOtherMouseDragged;
    } else if (kind == LL_MOUSE_DOWN) {
        type = button == 0 ? kCGEventLeftMouseDown
             : button == 1 ? kCGEventRightMouseDown : kCGEventOtherMouseDown;
    } else {
        type = button == 0 ? kCGEventLeftMouseUp
             : button == 1 ? kCGEventRightMouseUp : kCGEventOtherMouseUp;
    }
    CGEventRef ev = CGEventCreateMouseEvent(event_source(), type, CGPointMake(x, y), mb);
    if (!ev) return;
    // Double/triple clicks are recognised by this field, not by timing.
    if (clicks > 0) CGEventSetIntegerValueField(ev, kCGMouseEventClickState, clicks);
    set_mods(ev, flags);
    post(ev);
}

void ll_post_key(int keycode, int down, uint64_t flags) {
    CGEventRef ev = CGEventCreateKeyboardEvent(event_source(), (CGKeyCode)keycode, down ? true : false);
    if (!ev) return;
    set_mods(ev, flags);
    post(ev);
}

void ll_post_scroll(int lines_y, int lines_x) {
    CGEventRef ev = CGEventCreateScrollWheelEvent(event_source(), kCGScrollEventUnitLine, 2,
                                                  (int32_t)lines_y, (int32_t)lines_x);
    if (!ev) return;
    post(ev);
}
