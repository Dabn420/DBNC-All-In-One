package com.dabnsdomain.dbncallinone;

import android.content.Context;
import android.content.SharedPreferences;
import android.util.Base64;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.regex.Pattern;

/**
 * The phone's own Dabn Coin node: the same program as DBNC Node, built with the wallet. It keeps
 * DBNC's block chain on the phone, holds the wallet and gives the miner its work. The app talks to
 * it over its local RPC interface.
 */
final class Engine {
    /** DBNC Node uses 24199 and DBNC Wallet 24198, so all three apps can run on the same phone. */
    static final int RPC_PORT = 24197;
    static final int P2P_PORT = 24200;
    static final String SITE = "https://dabn420.github.io/Dabn-Coin-DBNC-/";
    static final String SOURCE = "https://github.com/Dabn420/Dabn-Coin-DBNC-";
    static final String EXPLORER = "https://dabn420.github.io/Dabn-Coin-DBNC-/explorer/";
    private static final String PREFS = "dbnc_all_in_one";

    private Engine() {}

    static final class RpcException extends Exception {
        final int code;
        RpcException(int code, String message) {
            super(message);
            this.code = code;
        }
    }

    static File dataDir(Context ctx) {
        File dir = new File(ctx.getFilesDir(), "dbnc");
        //noinspection ResultOfMethodCallIgnored
        dir.mkdirs();
        return dir;
    }

    static String program(Context ctx) {
        return ctx.getApplicationInfo().nativeLibraryDir + "/libdabncoind.so";
    }

    static SharedPreferences prefs(Context ctx) {
        return ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
    }

    /**
     * Gets the node's files ready. A power cut can leave a file empty, and the node refuses to start
     * with a damaged settings.json. That file only says which wallets to open, and the app opens
     * its own wallet by itself, so a damaged one is put aside.
     */
    static void prepare(Context ctx) throws Exception {
        for (String name : new String[]{"settings.json"}) {
            File f = new File(dataDir(ctx), name);
            if (!f.exists()) continue;
            try {
                new JSONObject(new String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8));
            } catch (org.json.JSONException e) {
                //noinspection ResultOfMethodCallIgnored
                f.renameTo(new File(dataDir(ctx), name + ".damaged"));
            }
        }
        File conf = new File(dataDir(ctx), "dabncoin.conf");
        if (conf.length() > 0) return;
        String text = "# The node of DBNC All In One. The app sets the rest when it starts the node.\n"
                + "server=1\n"
                + "listenonion=0\n"
                + "rpcbind=127.0.0.1\n"
                + "rpcallowip=127.0.0.1\n"
                + "printtoconsole=0\n"
                + "shrinkdebugfile=1\n"
                + "fallbackfee=0.00002\n";
        try (FileOutputStream out = new FileOutputStream(conf)) {
            out.write(text.getBytes(StandardCharsets.UTF_8));
            out.getFD().sync();
        }
    }

    // ---- extra nodes ----------------------------------------------------------------------------
    // At home, a phone can't reach the public nodes by the home's own internet address (most
    // routers don't loop that back), so the wallet can also be told the nodes' Wi-Fi addresses.

    static String extraNodes(Context ctx) {
        return prefs(ctx).getString("nodes", "");
    }

    private static final Pattern HOST = Pattern.compile("^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$");

    /** Checks and saves the extra nodes. Returns null when saved, or what is wrong. */
    static String saveExtraNodes(Context ctx, String text) {
        List<String> nodes = new ArrayList<>();
        for (String part : text.trim().split("[\\s,;]+")) {
            if (part.isEmpty()) continue;
            if (part.startsWith("addnode=")) part = part.substring(8);
            int colon = part.lastIndexOf(':');
            String host = colon > 0 ? part.substring(0, colon) : part;
            String port = colon > 0 ? part.substring(colon + 1) : "24200";
            if (!HOST.matcher(host).matches()) return "\"" + part + "\" should look like 192.168.1.23:24200.";
            try {
                int p = Integer.parseInt(port);
                if (p < 1 || p > 65535) throw new NumberFormatException();
            } catch (NumberFormatException e) {
                return "\"" + part + "\" has a bad port number.";
            }
            nodes.add(host + ":" + port);
        }
        prefs(ctx).edit().putString("nodes", String.join(" ", nodes)).apply();
        return null;
    }

    // ---- how the node runs ------------------------------------------------------------------------

    /** Keep the node running when the app is closed. */
    static boolean keepRunning(Context ctx) { return prefs(ctx).getBoolean("keep", false); }

    /** The node has to stay on: someone asked for it, or it's mining. */
    static boolean wanted(Context ctx) { return keepRunning(ctx) || Miner.enabled(ctx); }

    /** Let other nodes connect to this one. */
    static boolean listen(Context ctx) { return prefs(ctx).getBoolean("listen", false); }

    static int port(Context ctx) { return prefs(ctx).getInt("port", P2P_PORT); }

    /** Several phones at home can each listen on their own port. Returns null when saved, or what is wrong. */
    static String savePort(Context ctx, String text) {
        int p;
        try {
            p = Integer.parseInt(text.trim());
        } catch (NumberFormatException e) {
            return "The port must be a number.";
        }
        if (p < 1024 || p > 65535 || p >= 24197 && p <= 24199) return "Pick a port from 1024 to 65535 (not 24197, 24198 or 24199).";
        prefs(ctx).edit().putInt("port", p).apply();
        return null;
    }

    static List<String> command(Context ctx) {
        List<String> cmd = new ArrayList<>();
        cmd.add(program(ctx));
        cmd.add("-datadir=" + dataDir(ctx).getAbsolutePath());
        cmd.add("-rpcport=" + RPC_PORT);
        if (listen(ctx)) {
            cmd.add("-listen=1");
            cmd.add("-port=" + port(ctx));
            cmd.add("-maxconnections=40");
        } else {
            cmd.add("-listen=0");
            cmd.add("-maxconnections=12");
        }
        boolean roomy = listen(ctx) || Miner.enabled(ctx);
        cmd.add("-dbcache=" + (roomy ? 50 : 16));
        cmd.add("-maxmempool=" + (roomy ? 50 : 16));
        for (String n : extraNodes(ctx).split(" ")) {
            if (!n.isEmpty()) cmd.add("-addnode=" + n);
        }
        return cmd;
    }

    /** This phone's address on the Wi-Fi network (for example 192.168.1.23), or null when not on Wi-Fi. */
    static String wifiAddress() {
        try {
            for (java.net.NetworkInterface nif : java.util.Collections.list(java.net.NetworkInterface.getNetworkInterfaces())) {
                if (!nif.isUp() || nif.isLoopback() || !nif.getName().startsWith("wlan")) continue;
                for (java.net.InetAddress a : java.util.Collections.list(nif.getInetAddresses())) {
                    if (a instanceof java.net.Inet4Address && a.isSiteLocalAddress()) return a.getHostAddress();
                }
            }
        } catch (Exception ignored) {
        }
        return null;
    }

    /** Where mined coins go when no other address was typed: this app's own wallet, or "" without one. */
    static String ownMiningAddress(Context ctx) throws Exception {
        String a = prefs(ctx).getString("mine_own", "");
        if (!a.isEmpty() || !Vault.hasWallet(ctx)) return a;
        ensureLoaded(ctx);
        a = (String) wallet(ctx, "getnewaddress", new JSONObject().put("label", "Mining").put("address_type", "bech32"));
        prefs(ctx).edit().putString("mine_own", a).apply();
        return a;
    }

    // ---- RPC ------------------------------------------------------------------------------------

    /** Calls the node. params may be null, a JSONArray, or a JSONObject of named parameters. */
    static Object rpc(Context ctx, String method, Object params) throws Exception {
        return call(ctx, "/", method, params, 30_000);
    }

    /** Calls the node on behalf of the wallet. */
    static Object wallet(Context ctx, String method, Object params) throws Exception {
        return call(ctx, "/wallet/" + walletName(ctx), method, params, 30_000);
    }

    static Object wallet(Context ctx, String method, Object params, int timeoutMs) throws Exception {
        return call(ctx, "/wallet/" + walletName(ctx), method, params, timeoutMs);
    }

    static String walletName(Context ctx) {
        return prefs(ctx).getString("wallet_name", "dbnc");
    }

    private static Object call(Context ctx, String path, String method, Object params, int timeoutMs) throws Exception {
        File cookie = new File(dataDir(ctx), ".cookie");
        if (!cookie.exists()) throw new RpcException(-28, "The node is starting");
        String auth = new String(Files.readAllBytes(cookie.toPath()), StandardCharsets.UTF_8).trim();
        JSONObject body = new JSONObject();
        body.put("jsonrpc", "1.0");
        body.put("id", "app");
        body.put("method", method);
        body.put("params", params == null ? new JSONArray() : params);

        HttpURLConnection http = (HttpURLConnection) new URL("http://127.0.0.1:" + RPC_PORT + path).openConnection();
        http.setConnectTimeout(3000);
        http.setReadTimeout(timeoutMs);
        http.setRequestMethod("POST");
        http.setDoOutput(true);
        http.setRequestProperty("Content-Type", "application/json");
        http.setRequestProperty("Authorization",
                "Basic " + Base64.encodeToString(auth.getBytes(StandardCharsets.UTF_8), Base64.NO_WRAP));
        try {
            try (OutputStream out = http.getOutputStream()) {
                out.write(body.toString().getBytes(StandardCharsets.UTF_8));
            }
            int code = http.getResponseCode();
            InputStream in = code < 400 ? http.getInputStream() : http.getErrorStream();
            String text = readAll(in);
            JSONObject reply;
            try {
                reply = new JSONObject(text);
            } catch (Exception e) {
                throw new RpcException(-1, "Unexpected answer from the node (HTTP " + code + ")");
            }
            if (!reply.isNull("error")) {
                JSONObject err = reply.getJSONObject("error");
                throw new RpcException(err.optInt("code", -1), err.optString("message", "RPC error"));
            }
            return reply.get("result");
        } catch (java.net.ConnectException e) {
            throw new RpcException(-28, "The node is starting");
        } finally {
            http.disconnect();
        }
    }

    private static String readAll(InputStream in) throws Exception {
        if (in == null) return "{}";
        ByteArrayOutputStream buf = new ByteArrayOutputStream();
        byte[] chunk = new byte[8192];
        int n;
        while ((n = in.read(chunk)) > 0) buf.write(chunk, 0, n);
        in.close();
        return buf.toString("UTF-8");
    }

    /** Waits until the node answers (it takes a few seconds to start). */
    static void waitReady(Context ctx, long timeoutMs) throws Exception {
        long end = System.currentTimeMillis() + timeoutMs;
        Exception last = null;
        while (System.currentTimeMillis() < end) {
            try {
                rpc(ctx, "getblockchaininfo", null);
                return;
            } catch (Exception e) {
                last = e;
            }
            Thread.sleep(1000);
        }
        throw new Exception("The node did not start: " + (last == null ? "timeout" : last.getMessage()));
    }

    /** Loads the wallet into the node if it isn't loaded yet (the node also loads it at startup). */
    static void ensureLoaded(Context ctx) throws Exception {
        try {
            wallet(ctx, "getwalletinfo", null);
        } catch (RpcException e) {
            if (e.code != -18) throw e;
            try {
                rpc(ctx, "loadwallet", new JSONArray().put(walletName(ctx)));
            } catch (RpcException e2) {
                if (e2.code != -35) throw e2; // -35: already loaded
            }
        }
    }

    // ---- creating the wallet ------------------------------------------------------------------

    /**
     * Creates the node's wallet from a recovery phrase: a blank descriptor wallet, encrypted with
     * a random passphrase (kept in the Android Keystore), holding DBNC's two descriptors.
     *
     * @param restoring true to look through the whole chain for past payments.
     */
    static void createWallet(Context ctx, List<String> words, boolean restoring) throws Exception {
        waitReady(ctx, 180_000);
        // Pick a wallet name not used yet on this phone (an earlier setup may have stopped halfway).
        JSONObject dir = (JSONObject) rpc(ctx, "listwalletdir", null);
        JSONArray existing = dir.getJSONArray("wallets");
        String name = "dbnc";
        for (int n = 2; contains(existing, name); n++) name = "dbnc-" + n;

        byte[] raw = new byte[32];
        new java.security.SecureRandom().nextBytes(raw);
        String pass = Base64.encodeToString(raw, Base64.NO_WRAP);
        String xprv = Seed.masterXprv(Seed.toSeed(words, ""));
        String[] descs = Seed.descriptors(xprv);

        JSONObject create = new JSONObject()
                .put("wallet_name", name)
                .put("blank", true)
                .put("passphrase", pass)
                .put("load_on_startup", true);
        call(ctx, "/", "createwallet", create, 120_000);
        prefs(ctx).edit().putString("wallet_name", name).apply();

        call(ctx, "/wallet/" + name, "walletpassphrase", new JSONArray().put(pass).put(600), 60_000);
        try {
            JSONArray req = new JSONArray();
            for (int i = 0; i < 2; i++) {
                JSONObject info = (JSONObject) rpc(ctx, "getdescriptorinfo", new JSONArray().put(descs[i]));
                JSONObject d = new JSONObject()
                        .put("desc", descs[i] + "#" + info.getString("checksum"))
                        .put("active", true)
                        .put("internal", i == 1)
                        .put("timestamp", restoring ? (Object) 0 : "now");
                req.put(d);
            }
            JSONArray result = (JSONArray) call(ctx, "/wallet/" + name, "importdescriptors",
                    new JSONArray().put(req), 30 * 60_000);
            for (int i = 0; i < result.length(); i++) {
                JSONObject r = result.getJSONObject(i);
                if (!r.optBoolean("success")) {
                    JSONObject err = r.optJSONObject("error");
                    throw new Exception("Could not add the wallet's keys: " + (err == null ? r : err.optString("message")));
                }
            }
        } finally {
            try { call(ctx, "/wallet/" + name, "walletlock", null, 30_000); } catch (Exception ignored) { }
            Arrays.fill(raw, (byte) 0);
        }
        Vault.save(ctx, String.join(" ", words), pass);
    }

    private static boolean contains(JSONArray wallets, String name) throws Exception {
        for (int i = 0; i < wallets.length(); i++) {
            if (name.equals(wallets.getJSONObject(i).optString("name"))) return true;
        }
        return false;
    }

    /** Unlocks the wallet for a moment, runs the step, and locks it again. */
    static Object withUnlocked(Context ctx, Step step) throws Exception {
        String pass = Vault.passphrase(ctx);
        wallet(ctx, "walletpassphrase", new JSONArray().put(pass).put(60));
        try {
            return step.run();
        } finally {
            try { wallet(ctx, "walletlock", null); } catch (Exception ignored) { }
        }
    }

    interface Step {
        Object run() throws Exception;
    }
}
