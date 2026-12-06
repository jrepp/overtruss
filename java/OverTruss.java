import com.sun.source.tree.ImportTree;
import com.sun.source.util.JavacTask;
import com.sun.source.util.Trees;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.FileVisitResult;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.SimpleFileVisitor;
import java.nio.file.attribute.BasicFileAttributes;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.List;
import java.util.Set;
import javax.tools.Diagnostic;
import javax.tools.DiagnosticCollector;
import javax.tools.JavaFileObject;
import javax.tools.ToolProvider;

/** Source-launchable Java frontend. Parsing imports does not require a project classpath. */
public final class OverTruss {
    private static final String CODE = "java.hygiene.internal-jdk-imports";
    private static final Set<String> SKIP = Set.of(".git", ".gradle", ".idea", "build", "out", "target", "node_modules");

    public static void main(String[] args) {
        if (args.length == 1 && args[0].equals("list")) {
            System.out.println(CODE);
            return;
        }
        if (args.length != 3 || !args[0].equals("check") || !args[1].equals(CODE)) {
            System.err.println("Usage: java OverTruss.java list | check " + CODE + " SOURCE_DIRECTORY");
            System.exit(2);
        }
        try {
            System.exit(check(Path.of(args[2]).toAbsolutePath().normalize()));
        } catch (IOException | IllegalArgumentException e) {
            System.err.println(e.getMessage());
            System.exit(2);
        }
    }

    private static int check(Path root) throws IOException {
        if (!Files.isDirectory(root)) throw new IOException("Expected source directory: " + root);
        List<Path> files = new ArrayList<>();
        Files.walkFileTree(root, new SimpleFileVisitor<Path>() {
            @Override public FileVisitResult preVisitDirectory(Path dir, BasicFileAttributes attrs) {
                return !dir.equals(root) && SKIP.contains(dir.getFileName().toString())
                        ? FileVisitResult.SKIP_SUBTREE : FileVisitResult.CONTINUE;
            }
            @Override public FileVisitResult visitFile(Path file, BasicFileAttributes attrs) {
                if (attrs.isRegularFile() && file.toString().endsWith(".java")) files.add(file);
                return FileVisitResult.CONTINUE;
            }
        });
        if (files.isEmpty()) throw new IOException("No Java sources under " + root);
        files.sort(Comparator.naturalOrder());
        var compiler = ToolProvider.getSystemJavaCompiler();
        var errors = new DiagnosticCollector<JavaFileObject>();
        int findings = 0;
        try (var manager = compiler.getStandardFileManager(errors, null, StandardCharsets.UTF_8)) {
            var task = (JavacTask) compiler.getTask(null, manager, errors, List.of("-proc:none"), null,
                    manager.getJavaFileObjectsFromPaths(files));
            var positions = Trees.instance(task).getSourcePositions();
            for (var unit : task.parse()) {
                for (ImportTree declaration : unit.getImports()) {
                    String name = declaration.getQualifiedIdentifier().toString();
                    if (name.startsWith("jdk.internal.") || name.equals("sun.misc.Unsafe") || name.startsWith("sun.misc.Unsafe.")) {
                        long line = unit.getLineMap().getLineNumber(positions.getStartPosition(unit, declaration));
                        Path file = root.relativize(Path.of(unit.getSourceFile().toUri()));
                        System.out.printf("%s:%d %s %s%n", file, line, CODE, name);
                        findings++;
                    }
                }
            }
        }
        boolean incomplete = false;
        for (var diagnostic : errors.getDiagnostics()) {
            if (diagnostic.getKind() == Diagnostic.Kind.ERROR) {
                System.err.println(diagnostic);
                incomplete = true;
            }
        }
        System.out.printf("%s: %d restricted imports in %d Java files checked%n", CODE, findings, files.size());
        return incomplete ? 2 : findings == 0 ? 0 : 1;
    }
}
