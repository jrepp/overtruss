import com.sun.source.util.JavacTask;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import javax.tools.*;

final class JavacLint {
    static final String CODE = "java.types.javac-generic-warnings";

    static OverTruss.Scan scan(Path root, List<Path> files, JavaPolicy policy) throws IOException {
        var source = policy.javacSources();
        if (!Files.isDirectory(source)) throw new IOException("Missing javac.sources directory: " + source);
        for (var entry : policy.classpath()) {
            if (!Files.exists(entry)) throw new IOException("Missing javac.classpath entry: " + entry);
        }
        var units = files.stream().filter(f -> f.startsWith(source)).toList();
        if (units.isEmpty()) throw new IOException("No Java sources in " + source);
        var compiler = ToolProvider.getSystemJavaCompiler();
        var diagnostics = new DiagnosticCollector<JavaFileObject>();
        try (var manager = compiler.getStandardFileManager(diagnostics, Locale.ROOT, StandardCharsets.UTF_8)) {
            manager.setLocationFromPaths(StandardLocation.CLASS_PATH, policy.classpath());
            manager.setLocationFromPaths(StandardLocation.SOURCE_PATH, List.of());
            var options = List.of("-proc:none", "-Xlint:unchecked,rawtypes", "-Xmaxwarns", "0", "-Xmaxerrs", "0");
            var task = (JavacTask) compiler.getTask(null, manager, diagnostics, options, null,
                    manager.getJavaFileObjectsFromPaths(units));
            task.analyze();
        }
        var sites = new ArrayList<OverTruss.Finding>();
        var errors = new ArrayList<String>();
        for (var d : diagnostics.getDiagnostics()) {
            String file = d.getSource() == null ? "" : root.relativize(Path.of(d.getSource().toUri())).toString();
            String message = d.getMessage(Locale.ROOT).lines().findFirst().orElse(d.getCode());
            if (d.getKind() == Diagnostic.Kind.ERROR) errors.add(file + ":" + d.getLineNumber() + " " + message);
            // javac also issues unrelated mandatory warnings (e.g. internal proprietary APIs).
            if (d.getKind() == Diagnostic.Kind.WARNING || d.getKind() == Diagnostic.Kind.MANDATORY_WARNING) {
                if (d.getCode().contains("unchecked") || d.getCode().equals("compiler.warn.raw.class.use") ||
                        (d.getCode().equals("compiler.warn.prob.found.req") && message.contains("unchecked"))) {
                    sites.add(new OverTruss.Finding(file, d.getLineNumber(), message));
                }
            }
        }
        return new OverTruss.Scan(CODE, units.size(), sites, errors, root.relativize(source).toString().isEmpty() ?
                "." : root.relativize(source).toString());
    }
}
