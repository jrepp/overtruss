pub mod domain {
    use std::fs::{DirEntry, Metadata};

    /// Reads what a directory listing already returned; no file is touched.
    pub fn describe(entry: &DirEntry, metadata: &Metadata) -> String {
        let kind = if metadata.is_dir() { "dir" } else { "file" };
        format!("{} {kind} {}", entry.path().display(), metadata.len())
    }

    pub fn fresh(metadata: &Metadata) -> bool {
        metadata.modified().is_ok()
            && metadata.file_type().is_file()
            && !metadata.permissions().readonly()
            && !entry_name_is_hidden(metadata)
    }

    fn entry_name_is_hidden(_metadata: &Metadata) -> bool {
        false
    }

    /// Opens and reads a file: a file system effect.
    pub fn load(path: &str) -> usize {
        std::fs::read(path).map_or(0, |bytes| bytes.len())
    }
}

/// Lists a directory: the shell layer performs the I/O.
pub fn scan(dir: &str) -> Vec<String> {
    let mut found = Vec::new();
    for entry in std::fs::read_dir(dir).into_iter().flatten().flatten() {
        if let Ok(metadata) = entry.metadata() {
            found.push(domain::describe(&entry, &metadata));
        }
    }
    found
}
