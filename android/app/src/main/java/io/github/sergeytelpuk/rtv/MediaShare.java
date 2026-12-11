package io.github.sergeytelpuk.rtv;

import android.content.ContentResolver;
import android.content.Context;
import android.database.Cursor;
import android.net.Uri;
import android.provider.OpenableColumns;
import android.webkit.MimeTypeMap;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.Arrays;
import java.util.Comparator;
import java.util.Locale;

/** Copies a file picked with the system document picker into the Go data dir, where the backend serves it to the TV. */
final class MediaShare {
    interface Progress {
        void onProgress(int percent);
    }

    static final class Result {
        String name;
        String mime;
        String error;
    }

    private static final long MAX_BYTES = 8L << 30;
    private static final long FREE_MARGIN = 64L << 20;
    private static final int KEEP_FILES = 3;

    private MediaShare() {
    }

    static File shareDir(Context c) {
        return new File(new File(c.getFilesDir(), "tv"), "share");
    }

    /** Size in bytes of the picked document, or -1 if the provider does not tell. */
    static long sizeOf(Context c, Uri uri) {
        try (Cursor cur = c.getContentResolver().query(uri, new String[]{OpenableColumns.SIZE}, null, null, null)) {
            if (cur != null && cur.moveToFirst() && !cur.isNull(0)) {
                return cur.getLong(0);
            }
        } catch (RuntimeException ignored) {
            // provider without size
        }
        return -1;
    }

    static Result copy(Context c, Uri uri, Progress progress) {
        Result res = new Result();
        ContentResolver cr = c.getContentResolver();
        String mime = cr.getType(uri);
        String display = displayName(cr, uri);
        if (mime == null || mime.equals("application/octet-stream")) {
            mime = mimeFromName(display);
        }
        if (mime == null || !(mime.startsWith("video/") || mime.startsWith("image/"))) {
            res.error = "Pick a video or a photo.";
            return res;
        }
        long size = sizeOf(c, uri);
        if (size > MAX_BYTES) {
            res.error = "That file is too large to share (limit 8 GB).";
            return res;
        }
        File dir = shareDir(c);
        if (!dir.isDirectory() && !dir.mkdirs()) {
            res.error = "Cannot create the share folder.";
            return res;
        }
        // Old files go first so they do not count against the free space.
        prune(dir, KEEP_FILES - 1, null);
        if (size > 0 && dir.getUsableSpace() < size + FREE_MARGIN) {
            res.error = "Not enough free space on the phone to copy this file.";
            return res;
        }
        String name = uniqueName(dir, sanitize(display, mime));
        File part = new File(dir, name + ".part");
        File target = new File(dir, name);
        try (InputStream in = cr.openInputStream(uri);
             OutputStream out = new FileOutputStream(part)) {
            if (in == null) {
                res.error = "Cannot open the picked file.";
                return res;
            }
            byte[] buf = new byte[256 * 1024];
            long done = 0;
            int last = -1;
            int n;
            while ((n = in.read(buf)) > 0) {
                out.write(buf, 0, n);
                done += n;
                if (done > MAX_BYTES) {
                    throw new IOException("file is larger than 8 GB");
                }
                if (size > 0 && progress != null) {
                    int pct = (int) (done * 100 / size);
                    if (pct / 10 != last) {
                        last = pct / 10;
                        progress.onProgress(pct);
                    }
                }
            }
        } catch (IOException | RuntimeException e) {
            // Delete the partial copy; ENOSPC lands here too.
            //noinspection ResultOfMethodCallIgnored
            part.delete();
            res.error = "Could not copy the file: " + e.getMessage();
            return res;
        }
        if (!part.renameTo(target)) {
            //noinspection ResultOfMethodCallIgnored
            part.delete();
            res.error = "Could not save the copied file.";
            return res;
        }
        prune(dir, KEEP_FILES, target);
        res.name = name;
        res.mime = mime;
        return res;
    }

    private static String displayName(ContentResolver cr, Uri uri) {
        try (Cursor cur = cr.query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (cur != null && cur.moveToFirst() && !cur.isNull(0)) {
                return cur.getString(0);
            }
        } catch (RuntimeException ignored) {
            // fall through to the uri's last segment
        }
        return uri.getLastPathSegment();
    }

    private static String mimeFromName(String name) {
        if (name == null) {
            return null;
        }
        int dot = name.lastIndexOf('.');
        if (dot < 0) {
            return null;
        }
        return MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substring(dot + 1).toLowerCase(Locale.ROOT));
    }

    /** A flat, path-free file name: letters, digits, dot, dash, underscore and space only. */
    static String sanitize(String raw, String mime) {
        String s = raw == null ? "" : raw;
        int slash = Math.max(s.lastIndexOf('/'), s.lastIndexOf('\\'));
        if (slash >= 0) {
            s = s.substring(slash + 1);
        }
        StringBuilder b = new StringBuilder();
        for (int i = 0; i < s.length(); i++) {
            char ch = s.charAt(i);
            b.append(Character.isLetterOrDigit(ch) || ch == '.' || ch == '-' || ch == '_' || ch == ' ' ? ch : '_');
        }
        s = b.toString().trim();
        while (s.startsWith(".")) {
            s = s.substring(1);
        }
        if (s.length() > 100) {
            int dot = s.lastIndexOf('.');
            String ext = dot > 0 && s.length() - dot <= 8 ? s.substring(dot) : "";
            s = s.substring(0, 100 - ext.length()) + ext;
        }
        if (s.isEmpty()) {
            String ext = mime == null ? null : MimeTypeMap.getSingleton().getExtensionFromMimeType(mime);
            s = "media" + (ext == null ? "" : "." + ext);
        }
        return s;
    }

    private static String uniqueName(File dir, String name) {
        if (!new File(dir, name).exists()) {
            return name;
        }
        int dot = name.lastIndexOf('.');
        String stem = dot > 0 ? name.substring(0, dot) : name;
        String ext = dot > 0 ? name.substring(dot) : "";
        for (int i = 1; i < 1000; i++) {
            String candidate = stem + "-" + i + ext;
            if (!new File(dir, candidate).exists()) {
                return candidate;
            }
        }
        return stem + "-" + System.currentTimeMillis() + ext;
    }

    /** Keeps the newest {@code keep} files (and always {@code except}); removes the rest, including stale partial copies. */
    private static void prune(File dir, int keep, File except) {
        File[] files = dir.listFiles();
        if (files == null) {
            return;
        }
        Arrays.sort(files, Comparator.comparingLong(File::lastModified).reversed());
        int kept = 0;
        for (File f : files) {
            if (!f.isFile()) {
                continue;
            }
            if (f.equals(except) || (kept < keep && !f.getName().endsWith(".part"))) {
                kept++;
                continue;
            }
            //noinspection ResultOfMethodCallIgnored
            f.delete();
        }
    }
}
