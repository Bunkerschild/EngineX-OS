/* #64 Auto-Gain on a unit whose mixer takes the output far under full scale (PRIME 4: 14.8 dB). Measured against full scale every song there was a quiet
 * one and got all +9 dB, so two songs 10 dB apart stayed 10 dB apart. Now the levels count against where a full-level song comes out on that output:
 * a full-level song stays as it is, a quieter one is brought up towards it, and nothing comes out louder than a full-level song of the official software.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_auto_gain_headroom.c -ldl -lpthread -lm -o /tmp/t && /tmp/t */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>

#define N 225
#define RATE 48000
static int failed;
#define CHECK(ok, ...) do { int good_ = (ok); printf("%s: ", good_ ? "ok" : "FAIL"); printf(__VA_ARGS__); printf("\n"); failed += !good_; } while (0)

static void settings(const char *text) {
    static char path[] = "/tmp/enginex-test-headroom-conf";
    static long stamp = 1700000000;
    FILE *f = fopen(path, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f));
    struct timespec t[2] = {{stamp, 0}, {stamp, 0}};
    stamp += 5;
    assert(!utimensat(AT_FDCWD, path, t, 0));
    four_deck_settings = path;
    lim_poll_once();
}
static void board(const char *code) {
    static char path[] = "/tmp/enginex-test-headroom-board";
    FILE *f = fopen(path, "w");
    assert(f && fputs(code, f) >= 0 && !fclose(f));
    product_code_path = path;
    memset(master_gain, 0, sizeof master_gain);
    memset(master_lim, 0, sizeof master_lim);
    settings("lang=en\n");
    settings("auto_gain=1\n");
}

static float level;
static unsigned at;
static float song(unsigned i) { return level * sinf(6.2831853f * 997.0f * (float)(i % RATE) / RATE); }
static uint32_t fake_master(void *h, void *c, int ni, const float *const *in, int no, float *const *out, int frames) {
    (void)h; (void)c; (void)ni; (void)in;
    for (int i = 0; i < frames; i++, at++) for (int ch = 0; ch < no; ch++) out[ch][i] = song(at);
    return (uint32_t)no;
}
static float buf[8][N];
static void block(void) {
    float *out[8];
    for (int i = 0; i < 8; i++) out[i] = buf[i];
    assert(hook_master_output(NULL, NULL, 0, NULL, 8, out, N) == 8);
}
static void play(float amplitude, double seconds) {
    level = amplitude;
    for (int b = 0; b < (int)(seconds * RATE / N); b++) block();
}
/* The loudest sample of a pair over the next second, and whether it is the song to the bit. */
static float peak_of(int pair, int *exact) {
    float peak = 0;
    if (exact) *exact = 1;
    for (int b = 0; b < RATE / N; b++) {
        const unsigned from = at;
        block();
        for (int i = 0; i < N; i++) {
            peak = fmaxf(peak, fmaxf(fabsf(buf[pair * 2][i]), fabsf(buf[pair * 2 + 1][i])));
            if (exact && buf[pair * 2][i] != song(from + (unsigned)i)) *exact = 0;
        }
    }
    return peak;
}
static float db(float v) { return 20.0f * log10f(v); }
static float lin(float v) { return powf(10.0f, v / 20.0f); }

int main(void) {
    dsp_originals[DSP_MASTER] = (void *)fake_master;
    master_rate = RATE;
    int exact;

    /* The units that take the output down: the code, the pair, and where a full-level song comes out there (measured in their real 5.4.0 Engines). */
    static const struct { const char *code; int pair; float full; const char *name; } headroom[] = {
        {"JC11\n", 0, 0.1810f, "PRIME 4 Main"}, {"JC11\n", 2, 0.1810f, "PRIME 4 headphones"}, {"JC11S\n", 0, 0.1810f, "PRIME 4+ Main"},
        {"JC16\n", 0, 0.4006f, "PRIME 2 Main"}, {"JC16\n", 1, 0.4006f, "PRIME 2 headphones"}, {"JP11\n", 0, 0.4006f, "PRIME GO Main"},
        {"JP11S\n", 0, 0.4006f, "PRIME GO+ Main"}, {"RMZ2\n", 0, 0.3490f, "SYSTEM ONE Main"},
    };
    for (unsigned k = 0; k < sizeof headroom / sizeof *headroom; k++) {
        const float full = headroom[k].full;
        const char *who = headroom[k].name;
        const int p = headroom[k].pair;
        board(headroom[k].code);
        play(full, 12);
        float got = peak_of(p, &exact);
        CHECK(exact, "%s: a full-level song stays as it is, to the bit (%+.2f dB)", who, db(got / full));
        play(full * lin(-10), 30); /* the follower takes the loud part's level with it for a while */
        got = peak_of(p, NULL) / (full * lin(-10));
        CHECK(fabsf(db(got) - 5.56f) < 0.1f, "%s: a song 10 dB quieter is brought up by %.2f dB, to 4.4 dB under a full-level one", who, db(got));
        /* and straight into a full-level part, while the gain is still up */
        level = full;
        float most = 0;
        for (int i = 0; i < 4; i++) most = fmaxf(most, peak_of(p, NULL));
        CHECK(most <= full * 1.001f, "%s: the full-level part behind it is never louder than the official software plays it (%+.2f dB)", who, db(most / full));
        CHECK(peak_of(p, &exact) <= full * 1.001f && exact, "%s: and soon it is the song to the bit again", who);
        play(full * lin(-30), 14);
        got = peak_of(p, NULL) / (full * lin(-30));
        CHECK(fabsf(got - SC_GAIN_MAX) < 0.01f, "%s: a very quiet song gets all of +9 dB (%.2f)", who, got);
    }

    /* The gate moved with the headroom: -35 dB under a full-level song is music there, 50 dB under it is not. */
    board("JC11\n");
    play(0.1810f * lin(-35), 14);
    float got = peak_of(0, NULL) / (0.1810f * lin(-35));
    CHECK(fabsf(got - SC_GAIN_MAX) < 0.01f, "PRIME 4: a passage 35 dB under a full-level song is brought up (%.2f)", got);
    board("JC11\n");
    play(0.1810f * lin(-50), 14);
    got = peak_of(0, &exact);
    CHECK(exact, "PRIME 4: 50 dB under a full-level song nothing is pulled up");

    /* PRIME GO and SYSTEM ONE take Main down and not the headphones. */
    board("JP11\n");
    play(0.4006f, 14);
    got = peak_of(1, NULL) / 0.4006f;
    CHECK(fabsf(got - 0.6f / 0.4006f) < 0.01f, "PRIME GO headphones: against full scale, as before (%.3f)", got);
    board("RMZ2\n");
    play(0.3490f, 14);
    got = peak_of(1, NULL) / 0.3490f;
    CHECK(fabsf(got - 0.6f / 0.3490f) < 0.01f, "SYSTEM ONE headphones: against full scale, as before (%.3f)", got);

    /* The units with nothing to spare are as before. */
    static const char *const flat[] = {"JP21\n", "JP20\n", "NH08\n", "NH08S\n", "NH10\n", "JP24\n"};
    for (unsigned k = 0; k < sizeof flat / sizeof *flat; k++) {
        board(flat[k]);
        play(0.25f, 14);
        const float low = peak_of(0, NULL) / 0.25f;
        play(0.94f, 14);
        const float top = peak_of(0, &exact);
        play(0.007f, 14);
        CHECK(fabsf(low - 2.4f) < 0.01f && top <= SC_LIM_CEIL && fabsf(peak_of(0, NULL) / 0.007f - 1.0f) < 1e-3f,
              "%.*s: as before (%.3f at -12 dB, top %.3f, nothing under -42 dBFS)", (int)strlen(flat[k]) - 1, flat[k], low, top);
    }

    unlink("/tmp/enginex-test-headroom-conf");
    unlink("/tmp/enginex-test-headroom-board");
    puts(failed ? "Auto-Gain headroom: FAIL" : "Auto-Gain against each unit's own full level: PASS");
    return failed != 0;
}
