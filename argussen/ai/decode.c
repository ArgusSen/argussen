#include "decode.h"

#include <dlfcn.h>
#include <errno.h>
#include <malloc.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/resource.h>
#include <time.h>
#include <unistd.h>

// FFmpeg's libraries (already there for the ffmpeg program) are opened at run time, so neither their headers nor one
// certain version is needed to build. Only functions and the start of two structs are used, which have been the same in
// every version since 2012.
typedef struct {
  void *buf;
  int64_t pts, dts;
  uint8_t *data;
  int size;
} packet;
typedef struct {
  uint8_t *data[8];
  int linesize[8];
  uint8_t **extended_data;
  int width, height, nb_samples, format;
} frame;
enum { YUV420P = 0, BICUBIC = 4, LOG_ERROR = 16, TRY_AGAIN = -EAGAIN };

static struct {
  const void *(*find_decoder)(const char *);
  void *(*alloc_context)(const void *);
  void (*free_context)(void **);
  int (*open)(void *, const void *, void **);
  int (*send)(void *, const packet *);
  int (*receive)(void *, frame *);
  void (*flush)(void *);
  packet *(*packet_alloc)(void);
  int (*new_packet)(packet *, int);
  void (*packet_unref)(packet *);
  frame *(*frame_alloc)(void);
  void (*frame_unref)(frame *);
  void (*move_ref)(frame *, frame *);
  int (*dict_set)(void **, const char *, const char *, int);
  void (*dict_free)(void **);
  void (*log_callback)(void (*)(void *, int, const char *, va_list));
  void *(*scaler)(void *, int, int, int, int, int, int, int, void *, void *, const double *);
  int (*scale)(void *, const uint8_t *const *, const int *, int, int, uint8_t *const *, const int *);
} av;

static const char *load(void) {
  static const char *names[][3] = {{"libavutil.so.59", "libavcodec.so.61", "libswscale.so.8"},   // FFmpeg 7 (Debian 13)
                                   {"libavutil.so.60", "libavcodec.so.62", "libswscale.so.9"},   // 8
                                   {"libavutil.so.58", "libavcodec.so.60", "libswscale.so.7"}};  // 6
  void *u = 0, *c = 0, *s = 0;
  for (int i = 0; i < 3 && !(u && c && s); i++) {
    u = dlopen(names[i][0], RTLD_LAZY);
    c = u ? dlopen(names[i][1], RTLD_LAZY) : 0;
    s = c ? dlopen(names[i][2], RTLD_LAZY) : 0;
  }
  if (!s) return "FFmpeg's libraries are missing (libavcodec, libswscale)";
#define GET(lib, field, name) \
  if (!(*(void **)&av.field = dlsym(lib, name))) return "FFmpeg's libraries have no " name
  GET(c, find_decoder, "avcodec_find_decoder_by_name");
  GET(c, alloc_context, "avcodec_alloc_context3");
  GET(c, free_context, "avcodec_free_context");
  GET(c, open, "avcodec_open2");
  GET(c, send, "avcodec_send_packet");
  GET(c, receive, "avcodec_receive_frame");
  GET(c, flush, "avcodec_flush_buffers");
  GET(c, packet_alloc, "av_packet_alloc");
  GET(c, new_packet, "av_new_packet");
  GET(c, packet_unref, "av_packet_unref");
  GET(u, frame_alloc, "av_frame_alloc");
  GET(u, frame_unref, "av_frame_unref");
  GET(u, move_ref, "av_frame_move_ref");
  GET(u, dict_set, "av_dict_set");
  GET(u, dict_free, "av_dict_free");
  GET(u, log_callback, "av_log_set_callback");
  GET(s, scaler, "sws_getCachedContext");
  GET(s, scale, "sws_scale");
  return 0;
}

static uint32_t errors;
static void on_log(void *ctx, int level, const char *fmt, va_list args) {
  if (level <= LOG_ERROR) errors++;
}

static int all(int fd, void *buf, size_t n, int writing) {
  for (char *p = buf; n;) {
    ssize_t k = writing ? write(fd, p, n) : read(fd, p, n);
    if (k < 0 && errno == EINTR) continue;
    if (k <= 0) return 0;
    p += k;
    n -= k;
  }
  return 1;
}

static void *open_decoder(uint32_t hevc) {
  const void *codec = av.find_decoder(hevc ? "hevc" : "h264");
  void *ctx = codec ? av.alloc_context(codec) : 0, *opt = 0;
  if (!ctx) return 0;
  // one thread: a thread per core has a picture buffer per thread, and nothing here is in a hurry
  av.dict_set(&opt, "threads", "1", 0);
  if (av.open(ctx, codec, &opt) < 0) av.free_context(&ctx);
  av.dict_free(&opt);
  return ctx;
}

// put writes the picture as yuv420p, made at most max_w wide, and says how big it became. 0 = it does not fit.
static int put(const frame *f, uint8_t *dst, size_t room, int max_w, uint32_t *w, uint32_t *h) {
  static void *sws;
  int ow = (max_w && f->width > max_w ? max_w : f->width) & ~1;
  int oh = (int)((int64_t)f->height * ow / f->width) & ~1;
  *w = ow;
  *h = oh;
  if (ow < 2 || oh < 2 || (size_t)ow * oh * 3 / 2 > room) return 0;
  uint8_t *out[4] = {dst, dst + (size_t)ow * oh, dst + (size_t)ow * oh * 5 / 4};
  int stride[4] = {ow, ow / 2, ow / 2};
  if (f->format == YUV420P && ow == f->width && oh == f->height) {
    for (int p = 0; p < 3; p++)
      for (int y = 0; y < (p ? oh / 2 : oh); y++) memcpy(out[p] + (size_t)y * stride[p], f->data[p] + (ptrdiff_t)y * f->linesize[p], stride[p]);
    return 1;
  }
  sws = av.scaler(sws, f->width, f->height, f->format, ow, oh, YUV420P, BICUBIC, 0, 0, 0);
  return sws && av.scale(sws, (const uint8_t *const *)f->data, f->linesize, 0, f->height, out, stride) == oh;
}

enum { STREAMS = 256, STILL = STREAMS };  // the last one is for single pictures
enum { OP_DECODE, OP_CLOSE };

const char *decode_run(int in, int out, void *mem, unsigned long mem_size) {
  struct { uint32_t op, stream, hevc, packets, max_w; uint64_t at, room; } __attribute__((packed)) q;
  static void *ctx[STREAMS + 1];
  static uint32_t still_hevc;
  time_t still_used = 0;
  const char *err = load();
  if (err) return err;
  // from here on nothing new can be opened: no files and no connections, whatever a hostile stream may do in here
  struct rlimit none = {0, 0};
  if (setrlimit(RLIMIT_NOFILE, &none) || prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)) return "the rights cannot be given up";
  av.log_callback(on_log);
  packet *pkt = av.packet_alloc();
  frame *f = av.frame_alloc(), *newest = av.frame_alloc();
  while (all(in, &q, sizeof q, 0)) {
    struct timespec now;
    clock_gettime(CLOCK_MONOTONIC_COARSE, &now);
    if (q.stream > STREAMS || q.at > mem_size || q.room > mem_size - q.at) return "bad request";
    void **c = &ctx[q.stream];
    if (q.stream == STILL) {
      if (*c && still_hevc != q.hevc) av.free_context(c);
      still_hevc = q.hevc;
      still_used = now.tv_sec;
    } else if (ctx[STILL] && now.tv_sec - still_used > 10) {  // a full-size decoder holds up to 60 MB
      av.free_context(&ctx[STILL]);
      malloc_trim(0);
    }
    if (q.op == OP_CLOSE) {
      av.free_context(c);
      malloc_trim(0);
      continue;  // no answer
    }
    struct { uint32_t ok, w, h, source_w, source_h, errors; } a = {0};
    errors = 0;
    if (!*c && !(*c = open_decoder(q.hevc))) return "FFmpeg cannot open the decoder";
    int have = 0;
    for (uint32_t i = 0; i < q.packets; i++) {
      uint32_t n;
      if (!all(in, &n, sizeof n, 0) || n > 16 << 20 || av.new_packet(pkt, n) < 0) return "bad packet";
      if (!all(in, pkt->data, n, 0)) return "bad packet";
      if (av.send(*c, pkt) == TRY_AGAIN) errors++;  // cannot happen: every picture is taken out below
      av.packet_unref(pkt);
      if (q.stream == STILL) av.send(*c, 0);  // nothing more comes: give the picture now
      while (av.receive(*c, f) >= 0) {
        av.frame_unref(newest);
        av.move_ref(newest, f);
        have = 1;
      }
      if (q.stream == STILL) av.flush(*c);
    }
    a.source_w = have ? newest->width : 0;
    a.source_h = have ? newest->height : 0;
    if (have) a.ok = put(newest, (uint8_t *)mem + q.at, q.room, q.max_w, &a.w, &a.h);
    av.frame_unref(newest);
    a.errors = errors;
    if (!all(out, &a, sizeof a, 1)) break;
  }
  return 0;
}
