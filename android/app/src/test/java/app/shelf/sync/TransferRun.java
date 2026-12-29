package app.shelf.sync;

import java.io.*;
import java.net.*;
import java.util.Arrays;
import java.util.concurrent.atomic.AtomicLong;

/** Run against the Go fault-injection server with TestJava and TRANSFER_JAVA. */
public final class TransferRun {
    public static void main(String[] args) throws Exception {
        Transfer.Http open = (method, path) -> {
            HttpURLConnection c = (HttpURLConnection) new URL(args[0] + path).openConnection();
            c.setRequestMethod(method);
            c.setRequestProperty("X-Who", "android");
            return c;
        };
        for (int size : new int[]{(9 << 20) + 12345, 24 << 20, 30 << 20}) {
            String name = size == 30 << 20 ? "cut" : size == 24 << 20 ? "java4" : "java3";
            byte[] data = new byte[size];
            for (int i = 0; i < size; i++) data[i] = (byte)(i * 7 + i / 251);
            String dest = "/in?name=" + name;
            if (name.equals("cut")) {
                Transfer interrupted = new Transfer(open, null, null, (done, all) -> {
                    if (done >= 10 << 20) throw new IOException("interrupted");
                });
                try {
                    interrupted.send("POST", dest, "application/octet-stream", size, name, () -> new ByteArrayInputStream(data));
                    throw new AssertionError("Expected interruption");
                } catch (Transfer.Refused expected) {
                    if (!"interrupted".equals(expected.getMessage())) throw expected;
                }
            }
            AtomicLong first = new AtomicLong(-1);
            Transfer client = new Transfer(open, null, null, (done, all) -> first.compareAndSet(-1, done));
            Transfer.Answer a = client.send("POST", dest, "application/octet-stream", size, name, () -> new ByteArrayInputStream(data));
            if (a.code != 201 || (name.equals("cut") && first.get() <= 0)) throw new AssertionError(name + " " + a.code + " resumed at " + first);
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            String source = "/out?name=" + name;
            if (name.equals("cut")) {
                Transfer download = new Transfer(open, null, null, (done, all) -> {
                    if (done >= 5 << 20) throw new IOException("interrupted");
                });
                try {
                    download.fetch(source, 0, size, out);
                    throw new AssertionError("Expected interrupted download");
                } catch (IOException expected) {
                    if (out.size() == 0 || out.size() >= size) throw expected;
                }
            }
            client.fetch(source, out.size(), size, out);
            if (!Arrays.equals(data, out.toByteArray())) throw new AssertionError("Content mismatch");
        }
    }
}
