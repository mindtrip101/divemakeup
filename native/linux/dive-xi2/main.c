/* dive-xi2 — Slice 1A read-only XInput2 observer.
 * Fixed 96-byte little-endian frames. Layout matches internal/platform/xi2wire.
 * Injection extensions are intentionally not included or linked.
 */
#define _GNU_SOURCE
#include <errno.h>
#include <poll.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#include <sys/prctl.h>

#include <xcb/xcb.h>
#include <xcb/xinput.h>
#include <xcb/xkb.h>
#include <xkbcommon/xkbcommon.h>
#include <xkbcommon/xkbcommon-x11.h>
#include <xkbcommon/xkbcommon-keysyms.h>

enum {
	DIVE_XI2_VERSION = 1,
	DIVE_XI2_FRAME = 96,
	TYPE_HEARTBEAT = 1,
	TYPE_KEY = 2,
	TYPE_BUTTON = 3,
	TYPE_MOTION = 4,
	TYPE_HIERARCHY = 5,
	TYPE_DEVICE = 6,
	TYPE_FAULT = 7,
	TYPE_READY = 8,
	EDGE_PRESS = 1,
	EDGE_RELEASE = 2,
	EDGE_MOTION = 3,
	EDGE_CHANGE = 4,
	FLAG_XTEST = 1u << 0,
	FLAG_LOCK = 1u << 1,
	FLAG_REPEAT = 1u << 2,
	FLAG_ESCAPE = 1u << 3,
	FLAG_SCROLL = 1u << 4,
	FLAG_TOUCH = 1u << 5,
	USE_MASTER_KEYBOARD = 1,
	USE_MASTER_POINTER = 2,
	USE_SLAVE_KEYBOARD = 3,
	USE_SLAVE_POINTER = 4,
	USE_XTEST_KEYBOARD = 5,
	USE_XTEST_POINTER = 6,
	USE_FLOATING = 7,
	FAULT_DISPLAY = 1,
	FAULT_XI_VERSION = 2,
	FAULT_SELECT = 3,
	FAULT_DISCONNECT = 4,
	FAULT_WRITE = 5,
	FAULT_KEYMAP = 6,
	FAULT_OVERFLOW = 7,
	MAX_DEV = 64
};

/* XI2 XIKeyRepeat, copied as a numeric constant so this file does not include Xlib. */
#define DIVE_XI_KEY_REPEAT (1u << 16)

struct dev {
	uint16_t id;
	uint32_t use;
	uint32_t flags;
	char name[32];
};

static volatile sig_atomic_t g_stop;
static uint64_t g_seq;
static int g_fd = 1;
static struct dev g_devs[MAX_DEV];
static int g_ndev;
static struct xkb_keymap *g_keymap;

static void on_signal(int sig) {
	(void)sig;
	g_stop = 1;
}

static void put_u32(uint8_t *b, int off, uint32_t v) {
	b[off] = (uint8_t)(v & 0xff);
	b[off + 1] = (uint8_t)((v >> 8) & 0xff);
	b[off + 2] = (uint8_t)((v >> 16) & 0xff);
	b[off + 3] = (uint8_t)((v >> 24) & 0xff);
}

static void put_u64(uint8_t *b, int off, uint64_t v) {
	int i;
	for (i = 0; i < 8; i++) {
		b[off + i] = (uint8_t)((v >> (8 * i)) & 0xff);
	}
}

static uint64_t mono_ns(void) {
	struct timespec ts;
	if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0) {
		return 0;
	}
	return (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
}

static int write_full(const uint8_t *buf, size_t n) {
	size_t off = 0;
	while (off < n) {
		ssize_t w = write(g_fd, buf + off, n - off);
		if (w < 0) {
			if (errno == EINTR) {
				continue;
			}
			return -1;
		}
		if (w == 0) {
			return -1;
		}
		off += (size_t)w;
	}
	return 0;
}

static int emit(uint32_t type, uint32_t source, uint32_t detail, int32_t dx, int32_t dy,
		uint32_t flags, uint32_t use, uint32_t edge, const char *name) {
	uint8_t buf[DIVE_XI2_FRAME];
	memset(buf, 0, sizeof buf);
	g_seq++;
	put_u32(buf, 0, DIVE_XI2_VERSION);
	put_u32(buf, 4, type);
	put_u64(buf, 8, g_seq);
	put_u64(buf, 16, mono_ns());
	put_u32(buf, 24, source);
	put_u32(buf, 28, detail);
	put_u32(buf, 32, (uint32_t)dx);
	put_u32(buf, 36, (uint32_t)dy);
	put_u32(buf, 40, flags);
	put_u32(buf, 44, use);
	put_u32(buf, 48, edge);
	if (name) {
		size_t n = strlen(name);
		if (n > 31) {
			n = 31;
		}
		memcpy(buf + 56, name, n);
	}
	if (write_full(buf, sizeof buf) != 0) {
		return -1;
	}
	return 0;
}

static int emit_fault(uint32_t code) {
	return emit(TYPE_FAULT, 0, code, 0, 0, 0, 0, 0, NULL);
}

static int contains_xtest(const char *name) {
	char tmp[128];
	size_t i;
	size_t n = strlen(name);
	if (n >= sizeof tmp) {
		n = sizeof tmp - 1;
	}
	for (i = 0; i < n; i++) {
		char c = name[i];
		if (c >= 'A' && c <= 'Z') {
			c = (char)(c - 'A' + 'a');
		}
		tmp[i] = c;
	}
	tmp[n] = 0;
	return strstr(tmp, "xtest") != NULL;
}

static struct dev *find_dev(uint16_t id) {
	int i;
	for (i = 0; i < g_ndev; i++) {
		if (g_devs[i].id == id) {
			return &g_devs[i];
		}
	}
	return NULL;
}

static uint32_t use_of(uint16_t type, int xtest) {
	if (xtest && (type == XCB_INPUT_DEVICE_TYPE_SLAVE_POINTER || type == XCB_INPUT_DEVICE_TYPE_MASTER_POINTER)) {
		return USE_XTEST_POINTER;
	}
	if (xtest) {
		return USE_XTEST_KEYBOARD;
	}
	switch (type) {
	case XCB_INPUT_DEVICE_TYPE_MASTER_KEYBOARD:
		return USE_MASTER_KEYBOARD;
	case XCB_INPUT_DEVICE_TYPE_MASTER_POINTER:
		return USE_MASTER_POINTER;
	case XCB_INPUT_DEVICE_TYPE_SLAVE_KEYBOARD:
		return USE_SLAVE_KEYBOARD;
	case XCB_INPUT_DEVICE_TYPE_SLAVE_POINTER:
		return USE_SLAVE_POINTER;
	default:
		return USE_FLOATING;
	}
}

static int query_devices(xcb_connection_t *conn) {
	xcb_generic_error_t *err = NULL;
	xcb_input_xi_query_device_cookie_t ck = xcb_input_xi_query_device(conn, XCB_INPUT_DEVICE_ALL);
	xcb_input_xi_query_device_reply_t *rep = xcb_input_xi_query_device_reply(conn, ck, &err);
	xcb_input_xi_device_info_iterator_t it;
	if (err) {
		free(err);
		return -1;
	}
	if (!rep) {
		return -1;
	}
	it = xcb_input_xi_query_device_infos_iterator(rep);
	for (; it.rem; xcb_input_xi_device_info_next(&it)) {
		xcb_input_xi_device_info_t *info = it.data;
		const char *raw = xcb_input_xi_device_info_name(info);
		int nlen = xcb_input_xi_device_info_name_length(info);
		char name[64];
		int xtest;
		struct dev *d;
		if (nlen < 0) {
			nlen = 0;
		}
		if (nlen > 63) {
			nlen = 63;
		}
		memcpy(name, raw, (size_t)nlen);
		name[nlen] = 0;
		if (g_ndev >= MAX_DEV) {
			free(rep);
			emit_fault(FAULT_OVERFLOW);
			return -1;
		}
		xtest = contains_xtest(name);
		d = &g_devs[g_ndev++];
		d->id = info->deviceid;
		d->use = use_of(info->type, xtest);
		d->flags = xtest ? FLAG_XTEST : 0;
		memcpy(d->name, name, 32);
		d->name[31] = 0;
		if (emit(TYPE_DEVICE, d->id, 0, 0, 0, d->flags, d->use, 0, d->name) != 0) {
			free(rep);
			return -1;
		}
	}
	free(rep);
	return 0;
}

static int select_events(xcb_connection_t *conn, xcb_window_t root, int with_touch) {
	struct {
		xcb_input_event_mask_t head;
		uint32_t mask;
	} items[2];
	xcb_generic_error_t *err;
	uint32_t raw = (1u << XCB_INPUT_RAW_KEY_PRESS) | (1u << XCB_INPUT_RAW_KEY_RELEASE) |
		       (1u << XCB_INPUT_RAW_BUTTON_PRESS) | (1u << XCB_INPUT_RAW_BUTTON_RELEASE) |
		       (1u << XCB_INPUT_RAW_MOTION);
	memset(items, 0, sizeof items);
	if (with_touch) {
		raw |= (1u << XCB_INPUT_RAW_TOUCH_BEGIN) | (1u << XCB_INPUT_RAW_TOUCH_UPDATE) |
		       (1u << XCB_INPUT_RAW_TOUCH_END);
	}
	items[0].head.deviceid = XCB_INPUT_DEVICE_ALL_MASTER;
	items[0].head.mask_len = 1;
	items[0].mask = raw;
	items[1].head.deviceid = XCB_INPUT_DEVICE_ALL;
	items[1].head.mask_len = 1;
	items[1].mask = (1u << XCB_INPUT_HIERARCHY);
	err = xcb_request_check(conn, xcb_input_xi_select_events_checked(conn, root, 2, &items[0].head));
	if (err) {
		free(err);
		return -1;
	}
	return 0;
}

static void motion_axes(const xcb_input_raw_button_press_event_t *ev, int32_t *dx, int32_t *dy, int *scroll) {
	const uint32_t *mask = xcb_input_raw_button_press_valuator_mask(ev);
	int nmask = xcb_input_raw_button_press_valuator_mask_length(ev);
	const xcb_input_fp3232_t *vals = xcb_input_raw_button_press_axisvalues(ev);
	int nvals = xcb_input_raw_button_press_axisvalues_length(ev);
	int vi = 0;
	int m;
	*dx = 0;
	*dy = 0;
	*scroll = 0;
	if (!mask || !vals) {
		return;
	}
	for (m = 0; m < nmask; m++) {
		uint32_t bits = mask[m];
		int b;
		for (b = 0; b < 32; b++) {
			if (bits & (1u << b)) {
				int axis;
				if (vi >= nvals) {
					return;
				}
				axis = m * 32 + b;
				if (axis == 0) {
					*dx = vals[vi].integral;
				} else if (axis == 1) {
					*dy = vals[vi].integral;
				} else if (vals[vi].integral != 0 || vals[vi].frac != 0) {
					*scroll = 1;
				}
				vi++;
			}
		}
	}
}

static uint32_t key_flags(uint32_t detail, uint32_t raw_flags) {
	const xkb_keysym_t *syms = NULL;
	int n = 0;
	uint32_t flags = 0;
	if (raw_flags & DIVE_XI_KEY_REPEAT) {
		flags |= FLAG_REPEAT;
	}
	if (!g_keymap) {
		return flags;
	}
	n = xkb_keymap_key_get_syms_by_level(g_keymap, detail, 0, 0, &syms);
	if (n > 0 && syms) {
		xkb_keysym_t sym = syms[0];
		if (sym == XKB_KEY_Caps_Lock || sym == XKB_KEY_Num_Lock || sym == XKB_KEY_Scroll_Lock) {
			flags |= FLAG_LOCK;
		}
		if (sym == XKB_KEY_Escape) {
			flags |= FLAG_ESCAPE;
		}
	}
	return flags;
}

static int handle_raw(xcb_generic_event_t *ev, uint16_t event_type) {
	xcb_input_raw_key_press_event_t *raw = (xcb_input_raw_key_press_event_t *)ev;
	struct dev *src = find_dev(raw->sourceid);
	uint32_t flags = src ? src->flags : 0;
	uint32_t use = src ? src->use : 0;
	uint32_t edge = EDGE_PRESS;
	uint32_t type = TYPE_KEY;
	int32_t dx = 0, dy = 0;
	int scroll = 0;
	switch (event_type) {
	case XCB_INPUT_RAW_KEY_PRESS:
		type = TYPE_KEY;
		edge = EDGE_PRESS;
		flags |= key_flags(raw->detail, raw->flags);
		break;
	case XCB_INPUT_RAW_KEY_RELEASE:
		type = TYPE_KEY;
		edge = EDGE_RELEASE;
		flags |= key_flags(raw->detail, raw->flags);
		break;
	case XCB_INPUT_RAW_BUTTON_PRESS:
	case XCB_INPUT_RAW_BUTTON_RELEASE:
		type = TYPE_BUTTON;
		edge = event_type == XCB_INPUT_RAW_BUTTON_RELEASE ? EDGE_RELEASE : EDGE_PRESS;
		if (raw->detail >= 4 && raw->detail <= 7) {
			flags |= FLAG_SCROLL;
		}
		break;
	case XCB_INPUT_RAW_MOTION:
		type = TYPE_MOTION;
		edge = EDGE_MOTION;
		motion_axes((const xcb_input_raw_button_press_event_t *)ev, &dx, &dy, &scroll);
		if (scroll) {
			flags |= FLAG_SCROLL;
		}
		break;
	case XCB_INPUT_RAW_TOUCH_BEGIN:
		type = TYPE_BUTTON;
		edge = EDGE_PRESS;
		flags |= FLAG_TOUCH;
		break;
	case XCB_INPUT_RAW_TOUCH_UPDATE:
		type = TYPE_MOTION;
		edge = EDGE_MOTION;
		flags |= FLAG_TOUCH;
		break;
	case XCB_INPUT_RAW_TOUCH_END:
		type = TYPE_BUTTON;
		edge = EDGE_RELEASE;
		flags |= FLAG_TOUCH;
		break;
	default:
		return 0;
	}
	return emit(type, raw->sourceid, raw->detail, dx, dy, flags, use, edge, NULL);
}

static int heartbeat(xcb_connection_t *conn) {
	xcb_generic_error_t *err = NULL;
	xcb_get_input_focus_cookie_t ck = xcb_get_input_focus(conn);
	xcb_get_input_focus_reply_t *rep = xcb_get_input_focus_reply(conn, ck, &err);
	if (err) {
		free(err);
		return -1;
	}
	if (!rep) {
		return -1;
	}
	free(rep);
	return emit(TYPE_HEARTBEAT, 0, 0, 0, 0, 0, 0, 0, NULL);
}

int main(void) {
	const char *fd_env;
	int screen = 0;
	xcb_connection_t *conn;
	const xcb_query_extension_reply_t *ext;
	const xcb_setup_t *setup;
	xcb_screen_iterator_t iter;
	xcb_window_t root;
	xcb_generic_error_t *err = NULL;
	xcb_input_xi_query_version_reply_t *ver;
	struct xkb_context *xkb;
	int32_t core;
	int xfd;
	int touch = 1;
	uint64_t last_beat = 0;

	prctl(PR_SET_PDEATHSIG, SIGTERM);
	if (getppid() == 1) {
		return 0;
	}
	signal(SIGPIPE, SIG_IGN);
	signal(SIGTERM, on_signal);
	signal(SIGINT, on_signal);

	fd_env = getenv("DIVE_XI2_EVENT_FD");
	if (fd_env && fd_env[0]) {
		g_fd = atoi(fd_env);
		if (g_fd < 0) {
			return 2;
		}
	}

	conn = xcb_connect(NULL, &screen);
	if (!conn || xcb_connection_has_error(conn)) {
		emit_fault(FAULT_DISPLAY);
		if (conn) {
			xcb_disconnect(conn);
		}
		return 2;
	}
	ver = xcb_input_xi_query_version_reply(conn, xcb_input_xi_query_version(conn, 2, 2), &err);
	if (err || !ver || ver->major_version < 2 || (ver->major_version == 2 && ver->minor_version < 2)) {
		free(err);
		free(ver);
		emit_fault(FAULT_XI_VERSION);
		xcb_disconnect(conn);
		return 3;
	}
	free(ver);
	ext = xcb_get_extension_data(conn, &xcb_input_id);
	if (!ext || !ext->present) {
		emit_fault(FAULT_XI_VERSION);
		xcb_disconnect(conn);
		return 3;
	}
	setup = xcb_get_setup(conn);
	iter = xcb_setup_roots_iterator(setup);
	for (int i = 0; i < screen; i++) {
		xcb_screen_next(&iter);
	}
	if (!iter.data) {
		emit_fault(FAULT_DISPLAY);
		xcb_disconnect(conn);
		return 2;
	}
	root = iter.data->root;
	if (query_devices(conn) != 0) {
		emit_fault(FAULT_DISPLAY);
		xcb_disconnect(conn);
		return 2;
	}
	xkb = xkb_context_new(XKB_CONTEXT_NO_FLAGS);
	if (!xkb || !xkb_x11_setup_xkb_extension(conn, XKB_X11_MIN_MAJOR_XKB_VERSION, XKB_X11_MIN_MINOR_XKB_VERSION,
						 XKB_X11_SETUP_XKB_EXTENSION_NO_FLAGS, NULL, NULL, NULL, NULL)) {
		emit_fault(FAULT_KEYMAP);
		if (xkb) {
			xkb_context_unref(xkb);
		}
		xcb_disconnect(conn);
		return 3;
	}
	core = xkb_x11_get_core_keyboard_device_id(conn);
	if (core < 0) {
		emit_fault(FAULT_KEYMAP);
		if (xkb) {
			xkb_context_unref(xkb);
		}
		xcb_disconnect(conn);
		return 3;
	}
	g_keymap = xkb_x11_keymap_new_from_device(xkb, conn, core, XKB_KEYMAP_COMPILE_NO_FLAGS);
	if (!g_keymap) {
		emit_fault(FAULT_KEYMAP);
		xkb_context_unref(xkb);
		xcb_disconnect(conn);
		return 3;
	}
	if (select_events(conn, root, 1) != 0) {
		touch = 0;
		if (select_events(conn, root, 0) != 0) {
			emit_fault(FAULT_SELECT);
			xkb_keymap_unref(g_keymap);
			xkb_context_unref(xkb);
			xcb_disconnect(conn);
			return 4;
		}
	}
	if (emit(TYPE_READY, 0, touch ? 1u : 0u, 0, 0, 0, 0, 0, NULL) != 0) {
		emit_fault(FAULT_WRITE);
		xkb_keymap_unref(g_keymap);
		xkb_context_unref(xkb);
		xcb_disconnect(conn);
		return 5;
	}
	xfd = xcb_get_file_descriptor(conn);
	last_beat = mono_ns();
	if (heartbeat(conn) != 0) {
		emit_fault(FAULT_DISCONNECT);
		xkb_keymap_unref(g_keymap);
		xkb_context_unref(xkb);
		xcb_disconnect(conn);
		return 4;
	}
	while (!g_stop) {
		struct pollfd pfd;
		xcb_generic_event_t *ev;
		uint64_t now;
		if (getppid() == 1) {
			break;
		}
		pfd.fd = xfd;
		pfd.events = POLLIN;
		pfd.revents = 0;
		poll(&pfd, 1, 20);
		if (xcb_connection_has_error(conn)) {
			emit_fault(FAULT_DISCONNECT);
			break;
		}
		while ((ev = xcb_poll_for_event(conn)) != NULL) {
			uint8_t kind = ev->response_type & 0x7f;
			if (kind == XCB_GE_GENERIC) {
				xcb_ge_generic_event_t *ge = (xcb_ge_generic_event_t *)ev;
				if (ge->extension == ext->major_opcode) {
					if (ge->event_type == XCB_INPUT_HIERARCHY) {
						if (emit(TYPE_HIERARCHY, 0, 0, 0, 0, 0, 0, EDGE_CHANGE, NULL) != 0) {
							g_stop = 1;
						}
					} else if (handle_raw(ev, ge->event_type) != 0) {
						g_stop = 1;
					}
				}
			}
			free(ev);
			if (g_stop) {
				break;
			}
		}
		now = mono_ns();
		if (now - last_beat >= 100000000ull) {
			if (heartbeat(conn) != 0) {
				emit_fault(FAULT_DISCONNECT);
				break;
			}
			last_beat = now;
		}
	}
	xkb_keymap_unref(g_keymap);
	xkb_context_unref(xkb);
	xcb_disconnect(conn);
	return g_stop ? 0 : 4;
}
