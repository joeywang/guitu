package org.guitu.preview;

import java.util.function.LongSupplier;

// Owned by one Tunnel; start, cancel and callbacks all run on the main looper.
final class Expiry {
    interface Timer { void post(Runnable task, long delay); }

    private final LongSupplier clock;
    private final Timer timer;
    private final Runnable clear, stop;
    private Runnable current;

    Expiry(LongSupplier clock, Timer timer, Runnable clear, Runnable stop) {
        this.clock = clock;
        this.timer = timer;
        this.clear = clear;
        this.stop = stop;
    }

    void start(long until) {
        cancel();
        current = new Runnable() {
            @Override public void run() {
                if (current != this) return;
                long remaining = until - clock.getAsLong();
                if (remaining <= 0) {
                    current = null;
                    stop.run();
                } else {
                    // Handler uptime pauses in deep sleep. Recheck within one
                    // awake second after resume without waking the device.
                    timer.post(this, Math.min(remaining, 1000L));
                }
            }
        };
        current.run();
    }

    void cancel() {
        current = null;
        clear.run();
    }
}
