import java.util.List;
class Example { List<String> typed; List<?> cast(Object x) { return (List<?>) x; } }
