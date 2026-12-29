// Unpacks video for the server until its input ends (decode.go). Returns why it stopped, or NULL.
const char *decode_run(int in, int out, void *mem, unsigned long mem_size);
