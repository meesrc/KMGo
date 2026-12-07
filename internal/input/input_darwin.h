// C shim around CoreGraphics for the macOS backend. Only plain C types cross
// the cgo boundary; everything Apple specific lives in input_darwin.c.
#ifndef KMGO_INPUT_DARWIN_H
#define KMGO_INPUT_DARWIN_H

#include <stdint.h>

// Event kinds passed to goTapEvent.
#define LL_EV_MOVE 1        // a = delta x, b = delta y
#define LL_EV_BUTTON_DOWN 2 // a = button number (0 left, 1 right, 2 middle, 3.. extra)
#define LL_EV_BUTTON_UP 3
#define LL_EV_KEY_DOWN 4 // a = virtual keycode
#define LL_EV_KEY_UP 5
#define LL_EV_FLAGS 6  // a = virtual keycode of the modifier that changed
#define LL_EV_SCROLL 7 // sy/sx = vertical/horizontal delta in lines

// Mouse event kinds for ll_post_mouse.
#define LL_MOUSE_MOVE 0
#define LL_MOUSE_DOWN 1
#define LL_MOUSE_UP 2

// Accessibility permission; prompt != 0 shows the system dialog if missing.
int ll_trusted(int prompt);

// Event tap. ll_tap_create and ll_tap_run must be called on the same thread;
// ll_tap_run blocks until ll_tap_stop is called from any thread.
int ll_tap_create(void);
void ll_tap_run(void);
void ll_tap_stop(void);

// Desktop geometry in global display points (origin = top left of the main
// display).
void ll_bounds(double *x, double *y, double *w, double *h);
void ll_main_center(double *x, double *y);
void ll_cursor_pos(double *x, double *y);
void ll_warp(double x, double y);

// Injection. held is the button being dragged for LL_MOUSE_MOVE (-1 if none)
// and the button acted on otherwise. flags are CGEventFlags modifier bits.
void ll_post_mouse(int kind, double x, double y, int button, int clicks, uint64_t flags);
void ll_post_key(int keycode, int down, uint64_t flags);
void ll_post_scroll(int lines_y, int lines_x);

#endif
