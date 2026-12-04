//go:build linux

package sysbin

/*
#cgo pkg-config: gtk+-3.0
#include <gtk/gtk.h>
#include <stdlib.h>

typedef struct {
	const unsigned char *data;
	gsize len;
	int result;
	gboolean done;
	GMutex mutex;
	GCond cond;
} ClipRequest;

static gboolean set_clipboard_on_main(gpointer user_data) {
	ClipRequest *req = (ClipRequest *)user_data;
	GError *error = NULL;
	int res = 0;

	GInputStream *stream = g_memory_input_stream_new_from_data(req->data, req->len, NULL);
	if (!stream) {
		res = 1;
	} else {
		GdkPixbuf *pixbuf = gdk_pixbuf_new_from_stream(stream, NULL, &error);
		g_object_unref(stream);
		if (!pixbuf) {
			if (error) g_error_free(error);
			res = 2;
		} else {
			GtkClipboard *clipboard = gtk_clipboard_get(GDK_SELECTION_CLIPBOARD);
			if (!clipboard) {
				res = 3;
			} else {
				gtk_clipboard_set_image(clipboard, pixbuf);
				gtk_clipboard_store(clipboard);
			}
			g_object_unref(pixbuf);
		}
	}

	g_mutex_lock(&req->mutex);
	req->result = res;
	req->done = TRUE;
	g_cond_signal(&req->cond);
	g_mutex_unlock(&req->mutex);

	return G_SOURCE_REMOVE;
}

static int copy_png_gtk(const unsigned char *data, gsize len) {
	ClipRequest req;
	req.data = data;
	req.len = len;
	req.result = 0;
	req.done = FALSE;
	g_mutex_init(&req.mutex);
	g_cond_init(&req.cond);

	g_main_context_invoke(NULL, set_clipboard_on_main, &req);

	g_mutex_lock(&req.mutex);
	while (!req.done) {
		g_cond_wait(&req.cond, &req.mutex);
	}
	int res = req.result;
	g_mutex_unlock(&req.mutex);

	g_cond_clear(&req.cond);
	g_mutex_clear(&req.mutex);
	return res;
}
*/
import "C"
import (
	"fmt"
	"unsafe"
)

func CopyPNGToClipboardNative(pngBytes []byte) error {
	if len(pngBytes) == 0 {
		return fmt.Errorf("data PNG kosong")
	}
	code := C.copy_png_gtk((*C.uchar)(unsafe.Pointer(&pngBytes[0])), C.gsize(len(pngBytes)))
	if code != 0 {
		return fmt.Errorf("gagal menyalin gambar ke clipboard sistem (kode %d)", int(code))
	}
	return nil
}
