package org.guitu.preview;

// Fake Handler: time spent asleep advances the wall clock but not uptime.
public final class ExpiryTest {
    private long wall = 10000, uptime, due;
    private int stops;
    private Runnable pending;
    private final Expiry expiry = new Expiry(() -> wall, (task, delay) -> {
        check(delay > 0 && pending == null, "expected one future check");
        pending = task;
        due = uptime + delay;
    }, () -> pending = null, () -> stops++);

    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    private void awake(long millis) {
        long end = uptime + millis;
        while (pending != null && due <= end) {
            wall += due - uptime;
            uptime = due;
            Runnable task = pending;
            pending = null;
            task.run();
        }
        wall += end - uptime;
        uptime = end;
    }

    private void sleepAcrossDeadline() {
        expiry.start(wall + 15000);
        awake(250);
        wall += 20000;
        awake(1000);
        check(stops == 1 && pending == null, "still connected one second after wake");
    }

    private void normal() {
        expiry.start(wall + 2250);
        awake(2249);
        check(stops == 0, "early stop");
        Runnable last = pending;
        awake(1);
        last.run();
        check(stops == 1 && pending == null, "expected exactly one stop at deadline");
    }

    private void reconnect() {
        expiry.start(wall + 2000);
        Runnable stale = pending;
        expiry.cancel();
        check(pending == null, "manual stop left work queued");
        awake(3000);
        stale.run();
        check(stops == 0 && pending == null, "callback after manual stop");
        expiry.start(wall + 5000);
        Runnable current = pending;
        stale.run();
        check(stops == 0 && pending == current, "old callback affected replacement");
        awake(5000);
        check(stops == 1 && pending == null, "replacement did not expire");
    }

    public static void main(String[] args) {
        new ExpiryTest().sleepAcrossDeadline();
        new ExpiryTest().normal();
        new ExpiryTest().reconnect();
        System.out.println("Expiry: sleep, normal, manual stop and stale callbacks passed");
    }
}
