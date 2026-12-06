import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.Properties;
import java.util.Set;
import javax.lang.model.SourceVersion;

record JavaPolicy(int fileLines, int parameters, List<Boundary> boundaries, Path javacSources, List<Path> classpath) {
    record Boundary(String from, String forbidden) {
        boolean matches(String owner, String imported) {
            return (owner.equals(from) || owner.startsWith(from + ".")) && imported.startsWith(forbidden + ".");
        }
    }

    static JavaPolicy read(Path root) throws IOException {
        var properties = new Properties();
        Path path = root.resolve("overtruss-java.properties");
        if (!Files.notExists(path)) {
            try (var reader = Files.newBufferedReader(path)) { properties.load(reader); }
        }
        var keys = Set.of("file_lines", "max-parameters", "javac.sources", "javac.classpath");
        var boundaries = new ArrayList<Boundary>();
        for (String key : properties.stringPropertyNames()) {
            if (key.startsWith("forbid-imports.")) {
                String from = key.substring("forbid-imports.".length());
                for (String item : properties.getProperty(key).split(",", -1)) {
                    String target = item.strip();
                    if (!SourceVersion.isName(from) || !SourceVersion.isName(target))
                        throw new IOException("Expected Java package names in " + key);
                    boundaries.add(new Boundary(from, target));
                }
            } else if (!keys.contains(key)) throw new IOException("Unknown Java policy key: " + key);
        }
        String source = properties.getProperty("javac.sources");
        var classpath = new ArrayList<Path>();
        if (properties.containsKey("javac.classpath")) {
            if (source == null) throw new IOException("javac.classpath requires javac.sources");
            for (String entry : properties.getProperty("javac.classpath").split(",", -1)) {
                if (entry.isBlank()) throw new IOException("Empty javac.classpath entry");
                classpath.add(root.resolve(entry.strip()).normalize());
            }
        }
        if (source != null && source.isBlank()) throw new IOException("Empty javac.sources");
        Path sources = source == null ? null : root.resolve(source.strip()).normalize();
        if (sources != null && !sources.startsWith(root)) throw new IOException("javac.sources must be under the audit root");
        return new JavaPolicy(limit(properties, "file_lines", 1000), limit(properties, "max-parameters", 7),
                boundaries, sources, classpath);
    }

    private static int limit(Properties properties, String key, int fallback) throws IOException {
        try {
            int value = Integer.parseInt(properties.getProperty(key, Integer.toString(fallback)).strip());
            if (value > 0) return value;
        } catch (NumberFormatException ignored) {
            // Report the policy key for both malformed and out-of-range values.
        }
        throw new IOException(key + " must be a positive integer");
    }
}
