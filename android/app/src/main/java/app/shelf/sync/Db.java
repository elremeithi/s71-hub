package app.shelf.sync;

import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.database.sqlite.SQLiteDatabase;
import android.database.sqlite.SQLiteOpenHelper;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/** Sync folder pairs and the per-file state of the last two-way sync. */
public class Db extends SQLiteOpenHelper implements StateStore {
    public static class Pair {
        public long id;
        public long serverId = 1;   // which saved server (Prefs.Server) it syncs with
        public String localUri = "", localName = "", remotePath = "/";
        public SyncEngine.Mode mode = SyncEngine.Mode.TWO_WAY;
        public int intervalMinutes = 60;   // 0 = only when started by hand
        public boolean wifiOnly = true, chargingOnly = false;
        public long lastRun;
        public String lastResult = "";
        public boolean lastOk = true;
        public int deletes = KEEP;          // what a two-way sync does with deleted files
        public int heldPhone, heldServer;   // deletions that wait for an answer: gone from the phone, from the server

        public static final int KEEP = 0, SETTLING = 1, PASS = 2;

        public int held() { return heldPhone + heldServer; }

        public String modeLabel() { return mode == SyncEngine.Mode.MOVE ? "Move to server" : deletes == KEEP ? "Two-way" : "Two-way, with deletions"; }
    }

    private static Db instance;

    public static synchronized Db get(Context ctx) {
        if (instance == null) instance = new Db(ctx.getApplicationContext());
        return instance;
    }

    private Db(Context ctx) { super(ctx, "shelf.db", null, 3); }

    @Override
    public void onCreate(SQLiteDatabase db) {
        db.execSQL("CREATE TABLE pairs (id INTEGER PRIMARY KEY AUTOINCREMENT, local_uri TEXT, local_name TEXT, remote TEXT, mode TEXT," +
                " interval INTEGER, wifi INTEGER, charging INTEGER, last_run INTEGER DEFAULT 0, last_result TEXT DEFAULT '', last_ok INTEGER DEFAULT 1," +
                " server INTEGER DEFAULT 1, deletes INTEGER DEFAULT 0, held_phone INTEGER DEFAULT 0, held_server INTEGER DEFAULT 0)");
        db.execSQL("CREATE TABLE state (pair INTEGER, path TEXT, ls INTEGER, lm INTEGER, rs INTEGER, rm INTEGER, PRIMARY KEY (pair, path))");
    }

    @Override
    public void onUpgrade(SQLiteDatabase db, int oldV, int newV) {
        // 1.6: several servers. Existing sync folders belong to the first one (id 1).
        if (oldV < 2) db.execSQL("ALTER TABLE pairs ADD COLUMN server INTEGER DEFAULT 1");
        // 2.6: deletions can be passed on. Existing sync folders go on leaving them alone.
        if (oldV < 3) for (String c : new String[]{"deletes", "held_phone", "held_server"}) db.execSQL("ALTER TABLE pairs ADD COLUMN " + c + " INTEGER DEFAULT 0");
    }

    private static Pair read(Cursor c) {
        Pair p = new Pair();
        p.id = c.getLong(0);
        p.localUri = c.getString(1);
        p.localName = c.getString(2);
        p.remotePath = c.getString(3);
        p.mode = "MOVE".equals(c.getString(4)) ? SyncEngine.Mode.MOVE : SyncEngine.Mode.TWO_WAY;
        p.intervalMinutes = c.getInt(5);
        p.wifiOnly = c.getInt(6) != 0;
        p.chargingOnly = c.getInt(7) != 0;
        p.lastRun = c.getLong(8);
        p.lastResult = c.getString(9);
        p.lastOk = c.getInt(10) != 0;
        p.serverId = c.getLong(11);
        p.deletes = c.getInt(12);
        p.heldPhone = c.getInt(13);
        p.heldServer = c.getInt(14);
        return p;
    }

    private static final String COLS = "id, local_uri, local_name, remote, mode, interval, wifi, charging, last_run, last_result, last_ok, server, deletes, held_phone, held_server";

    public List<Pair> pairs() {
        List<Pair> out = new ArrayList<>();
        try (Cursor c = getReadableDatabase().rawQuery("SELECT " + COLS + " FROM pairs ORDER BY id", null)) {
            while (c.moveToNext()) out.add(read(c));
        }
        return out;
    }

    public Pair pair(long id) {
        try (Cursor c = getReadableDatabase().rawQuery("SELECT " + COLS + " FROM pairs WHERE id=?", new String[]{String.valueOf(id)})) {
            return c.moveToFirst() ? read(c) : null;
        }
    }

    public long save(Pair p) {
        ContentValues v = new ContentValues();
        v.put("local_uri", p.localUri);
        v.put("local_name", p.localName);
        v.put("remote", p.remotePath);
        v.put("mode", p.mode.name());
        v.put("interval", p.intervalMinutes);
        v.put("wifi", p.wifiOnly ? 1 : 0);
        v.put("charging", p.chargingOnly ? 1 : 0);
        v.put("server", p.serverId);
        v.put("deletes", p.deletes);
        v.put("held_phone", p.heldPhone);
        v.put("held_server", p.heldServer);
        SQLiteDatabase db = getWritableDatabase();
        if (p.id == 0) p.id = db.insert("pairs", null, v);
        else db.update("pairs", v, "id=?", new String[]{String.valueOf(p.id)});
        return p.id;
    }

    public void setResult(long id, String result, boolean ok) {
        ContentValues v = new ContentValues();
        v.put("last_run", System.currentTimeMillis());
        v.put("last_result", result);
        v.put("last_ok", ok ? 1 : 0);
        getWritableDatabase().update("pairs", v, "id=?", new String[]{String.valueOf(id)});
    }

    /** What a sync found out about deletions. */
    public void setDeletions(long id, boolean settled, int heldPhone, int heldServer) {
        ContentValues v = new ContentValues();
        v.put("held_phone", heldPhone);
        v.put("held_server", heldServer);
        getWritableDatabase().update("pairs", v, "id=?", new String[]{String.valueOf(id)});
        if (!settled) return;
        v.clear();
        v.put("deletes", Pair.PASS);
        // Only if it's still switched on.
        getWritableDatabase().update("pairs", v, "id=? AND deletes=" + Pair.SETTLING, new String[]{String.valueOf(id)});
    }

    public void delete(long id) {
        getWritableDatabase().delete("pairs", "id=?", new String[]{String.valueOf(id)});
        forget(id);
    }

    /** Drops the remembered state, so the next two-way sync treats both sides as new. */
    public void forget(long id) {
        getWritableDatabase().delete("state", "pair=?", new String[]{String.valueOf(id)});
    }

    @Override
    public Map<String, Rec> load(long pairId) {
        Map<String, Rec> out = new HashMap<>();
        try (Cursor c = getReadableDatabase().rawQuery("SELECT path, ls, lm, rs, rm FROM state WHERE pair=?", new String[]{String.valueOf(pairId)})) {
            while (c.moveToNext()) out.put(c.getString(0), new Rec(c.getLong(1), c.getLong(2), c.getLong(3), c.getLong(4)));
        }
        return out;
    }

    @Override
    public void save(long pairId, Map<String, Rec> recs) {
        SQLiteDatabase db = getWritableDatabase();
        db.beginTransaction();
        try {
            db.delete("state", "pair=?", new String[]{String.valueOf(pairId)});
            ContentValues v = new ContentValues();
            for (Map.Entry<String, Rec> e : recs.entrySet()) {
                v.clear();
                v.put("pair", pairId);
                v.put("path", e.getKey());
                v.put("ls", e.getValue().localSize);
                v.put("lm", e.getValue().localMtime);
                v.put("rs", e.getValue().remoteSize);
                v.put("rm", e.getValue().remoteMtime);
                db.insert("state", null, v);
            }
            db.setTransactionSuccessful();
        } finally {
            db.endTransaction();
        }
    }
}
