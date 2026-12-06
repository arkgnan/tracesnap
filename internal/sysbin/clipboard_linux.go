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
typedef struct {
	const unsigned char *data;
	gsize len;
	const char *text;
	int result;
	gboolean done;
	GMutex mutex;
	GCond cond;
} MultiClipRequest;

typedef struct {
	GdkPixbuf *pixbuf;
	char *text;
} MultiClipOwned;

static void multi_clip_get(GtkClipboard *clipboard, GtkSelectionData *selection_data, guint info, gpointer user_data) {
	MultiClipOwned *owned = (MultiClipOwned *)user_data;
	if (!owned) return;
	if (info == 1 && owned->pixbuf) {
		gtk_selection_data_set_pixbuf(selection_data, owned->pixbuf);
	} else if (info == 2 && owned->text) {
		gtk_selection_data_set_text(selection_data, owned->text, -1);
	}
}

static void multi_clip_clear(GtkClipboard *clipboard, gpointer user_data) {
	MultiClipOwned *owned = (MultiClipOwned *)user_data;
	if (!owned) return;
	if (owned->pixbuf) g_object_unref(owned->pixbuf);
	if (owned->text) g_free(owned->text);
	g_free(owned);
}

static gboolean set_multi_clipboard_on_main(gpointer user_data) {
	MultiClipRequest *req = (MultiClipRequest *)user_data;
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
				g_object_unref(pixbuf);
				res = 3;
			} else {
				MultiClipOwned *owned = g_new0(MultiClipOwned, 1);
				owned->pixbuf = pixbuf;
				owned->text = g_strdup(req->text ? req->text : "");

				GtkTargetList *tlist = gtk_target_list_new(NULL, 0);
				gtk_target_list_add_image_targets(tlist, 1, TRUE);
				gtk_target_list_add_text_targets(tlist, 2);

				gint n_targets = 0;
				GtkTargetEntry *targets = gtk_target_table_new_from_list(tlist, &n_targets);
				gtk_target_list_unref(tlist);

				gboolean ok = gtk_clipboard_set_with_data(
					clipboard,
					targets,
					n_targets,
					multi_clip_get,
					multi_clip_clear,
					owned
				);
				gtk_target_table_free(targets, n_targets);
				if (!ok) {
					multi_clip_clear(NULL, owned);
					res = 4;
				} else {
					gtk_clipboard_store(clipboard);
				}
			}
		}
	}

	g_mutex_lock(&req->mutex);
	req->result = res;
	req->done = TRUE;
	g_cond_signal(&req->cond);
	g_mutex_unlock(&req->mutex);

	return G_SOURCE_REMOVE;
}

static int copy_png_and_text_gtk(const unsigned char *data, gsize len, const char *text) {
	MultiClipRequest req;
	req.data = data;
	req.len = len;
	req.text = text;
	req.result = 0;
	req.done = FALSE;
	g_mutex_init(&req.mutex);
	g_cond_init(&req.cond);

	g_main_context_invoke(NULL, set_multi_clipboard_on_main, &req);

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

func CopyPNGAndTextToClipboardNative(pngBytes []byte, text string) error {
	if len(pngBytes) == 0 {
		return fmt.Errorf("data PNG kosong")
	}
	cText := C.CString(text)
	defer C.free(unsafe.Pointer(cText))
	code := C.copy_png_and_text_gtk((*C.uchar)(unsafe.Pointer(&pngBytes[0])), C.gsize(len(pngBytes)), cText)
	if code != 0 {
		return fmt.Errorf("gagal menyalin gambar + teks ke clipboard sistem (kode %d)", int(code))
	}
	return nil
}
