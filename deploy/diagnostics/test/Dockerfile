FROM eclipse-temurin:17-jdk-jammy@sha256:76751c16a2a07ec0960e659a2603491f8c79d95592173f6c0df8bf8ebab257cc
COPY deploy/diagnostics/test/*.java /fixture/
RUN javac --add-modules jdk.httpserver /fixture/*.java && \
    printf 'Premain-Class: NoisyAgent\n' > /fixture/agent.mf && \
    jar cfm /fixture/noisy-agent.jar /fixture/agent.mf -C /fixture NoisyAgent.class && \
    jlink --add-modules java.se,jdk.management,jdk.httpserver,jdk.unsupported \
      --strip-debug --compress=2 --no-man-pages --no-header-files --output /jre && \
    rm -rf /opt/java/openjdk
ENV JAVA_HOME=/jre
ENV JAVA_TOOL_OPTIONS="-javaagent:/fixture/noisy-agent.jar -Dopshub.fixture.instrumented=kept"
CMD ["/jre/bin/java", "-Xms32m", "-Xmx96m", "-XX:+UseSerialGC", "-cp", "/fixture", "DiagnosticFixture"]
