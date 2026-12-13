import java.lang.instrument.Instrumentation;

// Reproduce startup agents that put several log lines before java -version.
public class NoisyAgent {
    public static void premain(String args, Instrumentation instrumentation) {
        for (int i = 0; i < 5; i++) System.err.println("[fixture javaagent] startup log " + i);
    }
}
