import java.net.InetSocketAddress;
import com.sun.net.httpserver.HttpServer;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

public class DiagnosticFixture {
    public static volatile long sink;
    public static String idleProbe() { return "unused"; }
    public static String safeProbe() { return leaf(); }
    private static String leaf() { long x = 1; for (int i=0; i<50000; i++) x=x*1664525+1013904223; sink=x; return "probe:"+"x".repeat(512); }
    public static void main(String[] args) throws Exception {
        final long started = System.nanoTime();
        HttpServer server = HttpServer.create(new InetSocketAddress(8080), 0);
        server.createContext("/health", exchange -> {
            byte[] response = ("ok:" + started + ":" + System.getProperty("opshub.fixture.instrumented")).getBytes();
            exchange.sendResponseHeaders(200, response.length);
            exchange.getResponseBody().write(response);
            exchange.close();
        });
        server.start();
        Executors.newSingleThreadScheduledExecutor().scheduleAtFixedRate(DiagnosticFixture::safeProbe, 0, 500, TimeUnit.MILLISECONDS);
    }
}
