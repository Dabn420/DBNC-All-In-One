package com.dabnsdomain.dbncallinone;

import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.graphics.Typeface;
import android.net.Uri;
import android.os.PowerManager;
import android.provider.Settings;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.Switch;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.Locale;
import java.util.function.Consumer;

/** The tabs at the bottom, and the Miner, Node and Links pages. They need no PIN and no wallet. */
final class Pages {
    static final String RISK_TEXT = "Mining runs your phone's processor flat out for hours. It makes the phone hot, "
            + "wears out the battery faster and can permanently damage the battery and the phone. You use mining "
            + "entirely at your own risk. Dabn Coin (DBNC) and its developers are NOT liable for any damage to your "
            + "phone, its battery or anything else.";

    private final MainActivity a;
    private PhoneProfile phone;
    private boolean drawing;
    private volatile boolean polling;

    // Miner page
    private Switch mine, charging;
    private TextView speedView, stateView, netView, chanceView, foundView, tempView, eventView, threadsView, threadNote, hotView, coolView, addrView, addrNote;
    private Button fast, light;
    // Node page
    private Switch keep, listen;
    private TextView blockView, syncView, peersView, versionView, sizeView, homeView;
    private LinearLayout peerList;

    Pages(MainActivity activity) { a = activity; }

    static boolean isTab(String screen) { return "miner".equals(screen) || "node".equals(screen) || "links".equals(screen); }

    static String speed(double hs) {
        return hs >= 1000 ? String.format(Locale.US, "%.2f kH/s", hs / 1000) : String.format(Locale.US, hs < 100 ? "%.1f H/s" : "%.0f H/s", hs);
    }

    static String span(double seconds) {
        if (seconds < 90 * 60) return Math.max(1, Math.round(seconds / 60)) + " min";
        if (seconds < 48 * 3600) return Math.round(seconds / 3600) + " hours";
        if (seconds < 400 * 86400.0) return Math.round(seconds / 86400) + " days";
        return Math.round(seconds / 31557600) + " years";
    }

    // ---- the tabs -----------------------------------------------------------------------------------

    View bar(String current) {
        LinearLayout outer = new LinearLayout(a);
        outer.setOrientation(LinearLayout.VERTICAL);
        View line = new View(a);
        line.setBackgroundColor(Ui.EDGE);
        outer.addView(line, new LinearLayout.LayoutParams(-1, Math.max(1, a.dp(1))));
        LinearLayout bar = new LinearLayout(a);
        bar.setBackgroundColor(Ui.PANEL);
        outer.addView(bar);
        String[] ids = {"wallet", "miner", "node", "links"}, names = {"Wallet", "Miner", "Node", "Links"};
        for (int i = 0; i < ids.length; i++) {
            String id = ids[i];
            boolean on = id.equals(current);
            LinearLayout cell = new LinearLayout(a);
            cell.setOrientation(LinearLayout.VERTICAL);
            View mark = new View(a);
            mark.setBackgroundColor(on ? Ui.GOLD : Ui.PANEL);
            cell.addView(mark, new LinearLayout.LayoutParams(-1, a.dp(3)));
            TextView t = a.text(names[i], 16, on ? Ui.GOLD : Ui.TEXT, true);
            t.setGravity(Gravity.CENTER);
            cell.addView(t, new LinearLayout.LayoutParams(-1, a.dp(53)));
            cell.setContentDescription(names[i] + (on ? ", open" : ""));
            cell.setClickable(true);
            cell.setFocusable(true);
            cell.setOnClickListener(v -> { if (!on) show(id); });
            bar.addView(cell, new LinearLayout.LayoutParams(0, -2, 1));
        }
        return outer;
    }

    void show(String id) {
        switch (id) {
            case "miner": miner(); break;
            case "node": node(); break;
            case "links": links(); break;
            default: a.route();
        }
        a.onTab();
    }

    /** Every few seconds while one of the tabs shows. */
    void tick() {
        String s = a.screen;
        if (polling || "links".equals(s)) return;
        polling = true;
        new Thread(() -> {
            try {
                if ("miner".equals(s)) pollMiner(); else pollNode();
            } finally {
                polling = false;
            }
        }).start();
    }

    private void ui(String page, Runnable r) {
        a.runOnUiThread(() -> { if (page.equals(a.screen)) r.run(); });
    }

    private Switch sw(LinearLayout parent, String label, boolean on, Consumer<Boolean> changed) {
        Switch s = new Switch(a);
        s.setText(label);
        s.setTextColor(Ui.BRIGHT);
        s.setTypeface(Typeface.SERIF);
        s.setTextSize(16);
        s.setMinHeight(a.dp(48));
        s.setChecked(on);
        s.setOnCheckedChangeListener((b, v) -> { if (!drawing) changed.accept(v); });
        parent.addView(s, new LinearLayout.LayoutParams(-1, -2));
        return s;
    }

    private void set(Switch s, boolean on) {
        drawing = true;
        s.setChecked(on);
        drawing = false;
    }

    private TextView note(LinearLayout parent, String s) {
        TextView t = a.text(s, 14, Ui.TEXT, false);
        t.setPadding(0, a.dp(4), 0, 0);
        parent.addView(t);
        return t;
    }

    // ---- miner ----------------------------------------------------------------------------------------

    private void miner() {
        if (phone == null) phone = PhoneProfile.detect(a);
        LinearLayout root = a.page("miner", "Mine Dabn Coin");
        LinearLayout m = a.panel(root, "Miner");
        speedView = a.text("Off", 34, Ui.MUTED, true);
        m.addView(speedView);
        stateView = a.text("", 15, Ui.TEXT, false);
        m.addView(stateView);
        eventView = a.text("", 14, Ui.GOOD, false);
        m.addView(eventView);
        mine = sw(m, "Mine on this phone", Miner.enabled(a), this::switchMining);
        charging = sw(m, "Only while it's charging", Miner.onlyCharging(a), on -> Miner.prefs(a).edit().putBoolean("mine_charging", on).apply());

        LinearLayout w = a.panel(root, "Before you mine");
        w.addView(a.text(RISK_TEXT, 14, Ui.BAD, false));
        note(w, "What to expect: every block pays 4.2 DBNC to one miner. A phone is slow next to a PC, so it can take very long, "
                + "or never happen. DBNC has no set price, and nobody promises that it will be worth anything.");

        LinearLayout c = a.panel(root, "Where the coins go");
        addrView = a.text("–", 14, Ui.GOLD, true);
        addrView.setTypeface(Typeface.MONOSPACE);
        addrView.setTextIsSelectable(true);
        c.addView(addrView);
        addrNote = note(c, "");
        foundView = Ui.row(a, c, "Blocks found here");
        chanceView = Ui.row(a, c, "A block about every");
        netView = Ui.row(a, c, "Whole network");
        Button change = a.button("Use another address", false);
        a.spaced(c, change, 10);
        change.setOnClickListener(v -> {
            // With a wallet on the phone, only its owner may send the coins somewhere else.
            if (Vault.hasWallet(a)) a.approve("Change where the coins go", this::editAddress); else editAddress();
        });

        LinearLayout h = a.panel(root, "How hard it works");
        note(h, phone.name + (phone.chip.isEmpty() ? "" : " (" + phone.chip + ")") + "\n" + phone.summary());
        threadsView = stepper(h, "Threads", d -> {
            int n = Math.max(1, Math.min(Miner.threads(a, phone) + d, phone.cores));
            Miner.prefs(a).edit().putInt("mine_threads", n).apply();
        });
        threadNote = note(h, "");
        fast = a.button("Fast", false);
        light = a.button("Light", false);
        a.buttonRow(h, fast, light);
        fast.setOnClickListener(v -> {
            if (!phone.fastAllowed) {
                a.toast("Fast needs about 4 GB of memory. This phone has " + Math.round(phone.ramBytes / 1e9) + " GB.");
                return;
            }
            Miner.prefs(a).edit().putBoolean("mine_fast", true).apply();
            drawMiner();
        });
        light.setOnClickListener(v -> { Miner.prefs(a).edit().putBoolean("mine_fast", false).apply(); drawMiner(); });
        note(h, "Fast uses about 2 GB of memory and mines about 5 times faster. Light uses 256 MB.");
        Button best = a.button("Use the suggested settings", false);
        a.spaced(h, best, 12);
        best.setOnClickListener(v -> {
            Miner.prefs(a).edit().putInt("mine_threads", phone.suggestedThreads).putBoolean("mine_fast", phone.suggestFast).apply();
            drawMiner();
        });

        LinearLayout t = a.panel(root, "Battery temperature");
        tempView = Ui.row(a, t, "Now");
        hotView = stepper(t, "Pause above", d -> temps(d, 0));
        coolView = stepper(t, "Start again below", d -> temps(0, d));

        LinearLayout g = a.panel(root, "Graphics card mining");
        note(g, "That's for NVIDIA cards in a PC. Get DBNC All In One for Windows; it picks the right CUDA tools for the card.");
        drawMiner();
    }

    private TextView stepper(LinearLayout parent, String label, Consumer<Integer> change) {
        LinearLayout r = new LinearLayout(a);
        r.setGravity(Gravity.CENTER_VERTICAL);
        r.setPadding(0, a.dp(8), 0, 0);
        r.addView(a.text(label, 16, Ui.TEXT, false), new LinearLayout.LayoutParams(0, -2, 1));
        Button less = a.button("−", false), more = a.button("+", false);
        less.setContentDescription(label + ", less");
        more.setContentDescription(label + ", more");
        TextView v = a.text("–", 17, Ui.BRIGHT, true);
        v.setGravity(Gravity.CENTER);
        r.addView(less, new LinearLayout.LayoutParams(a.dp(52), a.dp(48)));
        r.addView(v, new LinearLayout.LayoutParams(a.dp(64), -2));
        r.addView(more, new LinearLayout.LayoutParams(a.dp(52), a.dp(48)));
        parent.addView(r);
        less.setOnClickListener(x -> { change.accept(-1); drawMiner(); });
        more.setOnClickListener(x -> { change.accept(+1); drawMiner(); });
        return v;
    }

    private void temps(int hot, int cool) {
        int h = Miner.hotC(a) + hot, c = Miner.resumeC(a) + cool;
        if (hot < 0 && c > h - 2) c = h - 2;
        String problem = Miner.saveTemps(a, h, c);
        if (problem != null) a.toast(problem);
    }

    private void switchMining(boolean on) {
        if (!on) {
            Miner.prefs(a).edit().putBoolean("mine", false).apply();
            EngineService.apply(a);
            EngineService.hold(a);
            drawMiner();
            return;
        }
        if (!Miner.riskAccepted(a)) {
            set(mine, false);
            new AlertDialog.Builder(a)
                    .setTitle("Mining can damage your phone")
                    .setMessage(RISK_TEXT + "\n\nTurn mining on anyway?")
                    .setNegativeButton("Cancel", null)
                    .setPositiveButton("I accept the risk", (d, w) -> {
                        Miner.prefs(a).edit().putBoolean("mine_risk_ok", true).apply();
                        switchMining(true);
                    })
                    .show();
            return;
        }
        if (Miner.typedAddress(a).isEmpty() && !Vault.hasWallet(a)) {
            set(mine, false);
            new AlertDialog.Builder(a)
                    .setTitle("Where should the coins go?")
                    .setMessage("Make a wallet in this app first, or type a DBNC address you have already.")
                    .setNegativeButton("Make a wallet", (d, w) -> show("wallet"))
                    .setPositiveButton("Type an address", (d, w) -> editAddress())
                    .show();
            return;
        }
        Miner.prefs(a).edit().putBoolean("mine", true).apply();
        EngineService.hold(a);
        askBattery();
        drawMiner();
    }

    private void editAddress() {
        LinearLayout box = new LinearLayout(a);
        box.setPadding(a.dp(22), a.dp(8), a.dp(22), 0);
        EditText e = Ui.field(a, "dbnc1q…", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD);
        e.setTypeface(Typeface.MONOSPACE);
        e.setText(Miner.typedAddress(a));
        box.addView(e, new LinearLayout.LayoutParams(-1, -2));
        AlertDialog d = new AlertDialog.Builder(a)
                .setTitle("Where the coins go")
                .setMessage(Vault.hasWallet(a) ? "Leave it empty to use your wallet in this app." : "A DBNC address, like the one DBNC Wallet shows under Receive.")
                .setView(box)
                .setNegativeButton("Cancel", null)
                .setNeutralButton("Paste", null)
                .setPositiveButton("Save", null)
                .create();
        d.setOnShowListener(x -> {
            d.getButton(AlertDialog.BUTTON_NEUTRAL).setOnClickListener(v -> {
                ClipData clip = a.getSystemService(ClipboardManager.class).getPrimaryClip();
                if (clip != null && clip.getItemCount() > 0 && clip.getItemAt(0).getText() != null) {
                    e.setText(Ui.parseUri(clip.getItemAt(0).getText().toString())[0]);
                }
            });
            d.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
                String s = Ui.parseUri(e.getText().toString())[0];
                if (s.isEmpty() && Vault.hasWallet(a)) { saveAddress("", d); return; }
                new Thread(() -> {
                    String wrong = null;
                    try {
                        if (!((JSONObject) Engine.rpc(a, "validateaddress", new JSONArray().put(s))).optBoolean("isvalid")) wrong = "That isn't a DBNC address. Check it.";
                    } catch (Exception ex) {
                        wrong = "The node is still starting, so the address can't be checked yet. Try again in a moment.";
                    }
                    String problem = wrong;
                    a.runOnUiThread(() -> { if (problem != null) a.toast(problem); else saveAddress(s, d); });
                }).start();
            });
        });
        d.show();
    }

    private void saveAddress(String s, AlertDialog d) {
        Miner.prefs(a).edit().putString("mine_address", s).apply();
        d.dismiss();
        if ("miner".equals(a.screen)) drawMiner();
    }

    private void drawMiner() {
        boolean on = Miner.enabled(a);
        set(mine, on);
        set(charging, Miner.onlyCharging(a));
        speedView.setText(!on ? "Off" : Miner.good && Miner.rate > 0 ? speed(Miner.rate) : Miner.good ? "Starting…" : "Waiting");
        speedView.setTextColor(on && Miner.good ? Ui.GOLD : Ui.MUTED);
        String st = on ? "Off".equals(Miner.status) ? "Starting…" : Miner.status : "";
        stateView.setText(st);
        stateView.setVisibility(st.isEmpty() || "Mining".equals(st) ? View.GONE : View.VISIBLE);
        eventView.setText(Miner.lastEvent == null ? "" : Miner.lastEvent);
        eventView.setTextColor(Miner.lastEvent != null && Miner.lastEvent.startsWith("Found") ? Ui.GOOD : Ui.TEXT);
        eventView.setVisibility(Miner.lastEvent == null ? View.GONE : View.VISIBLE);
        String addr = Miner.address(a);
        boolean own = Miner.typedAddress(a).isEmpty();
        addrView.setText(addr.isEmpty() ? Vault.hasWallet(a) ? "Your wallet here" : "Nowhere yet" : addr);
        addrNote.setText(own ? Vault.hasWallet(a) ? "Your own wallet in this app." : "Make a wallet first, or type an address." : "An address you typed.");
        foundView.setText(String.valueOf(Miner.blocksFound(a)));
        netView.setText(Miner.networkRate > 0 ? speed(Miner.networkRate) : "–");
        chanceView.setText(on && Miner.rate > 0 && Miner.difficulty > 0 ? span(Miner.difficulty / Miner.rate) : "–");
        int n = Miner.threads(a, phone);
        threadsView.setText(String.valueOf(n));
        threadNote.setText(n > phone.suggestedThreads ? "More than the suggested " + phone.suggestedThreads + " usually makes the phone hotter without mining faster."
                : n < phone.suggestedThreads ? "Fewer than the suggested " + phone.suggestedThreads + ": cooler and slower." : phone.reason);
        boolean f = Miner.fast(a, phone);
        mark(fast, "Fast", f);
        mark(light, "Light", !f);
        tempView.setText(Miner.batteryC > 0 ? String.format(Locale.US, "%.1f°C", Miner.batteryC) : "–");
        hotView.setText(Miner.hotC(a) + "°C");
        coolView.setText(Miner.resumeC(a) + "°C");
    }

    private void mark(Button b, String label, boolean on) {
        b.setText(on ? "✓ " + label : label);
        b.setTextColor(on ? Ui.GOLD : Ui.TEXT);
    }

    private void pollMiner() {
        try {
            if (Miner.address(a).isEmpty() && Vault.hasWallet(a)) Engine.ownMiningAddress(a);
        } catch (Exception ignored) {
            // The node is still starting; the page says so.
        }
        ui("miner", this::drawMiner);
    }

    /** Phones put apps to sleep to save the battery; Android asks the person to allow an exception. */
    private void askBattery() {
        PowerManager pm = a.getSystemService(PowerManager.class);
        if (pm.isIgnoringBatteryOptimizations(a.getPackageName())) return;
        try {
            a.startActivity(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:" + a.getPackageName())));
        } catch (Exception ignored) {
        }
    }

    // ---- node -----------------------------------------------------------------------------------------

    private void node() {
        LinearLayout root = a.page("node", "Your own node");
        LinearLayout n = a.panel(root, "Node");
        blockView = a.text("Starting…", 34, Ui.MUTED, true);
        n.addView(blockView);
        syncView = a.text("", 15, Ui.TEXT, false);
        n.addView(syncView);
        peersView = Ui.row(a, n, "Connections");
        sizeView = Ui.row(a, n, "Size on this phone");
        versionView = Ui.row(a, n, "Dabn Coin version");
        keep = sw(n, "Keep running when I close the app", Engine.keepRunning(a), on -> {
            Engine.prefs(a).edit().putBoolean("keep", on).apply();
            EngineService.hold(a);
            if (on) askBattery();
        });
        note(n, "Off: it runs while the app is open. On: it also starts again when the phone turns on. Mining keeps it running too. "
                + "Stop it any time from its notification.");

        LinearLayout h = a.panel(root, "Help the network");
        listen = sw(h, "Let other nodes connect to this one", Engine.listen(a), on -> {
            Engine.prefs(a).edit().putBoolean("listen", on).apply();
            EngineService.restart(a);
            a.toast("The node starts again with this setting.");
        });
        homeView = note(h, "");
        Button port = a.button("Change the port", false);
        a.spaced(h, port, 10);
        port.setOnClickListener(v -> editPort());

        LinearLayout x = a.panel(root, "Extra nodes");
        note(x, "The node finds others by itself. At home, a phone may not reach your own public nodes: add their Wi-Fi addresses here, one per line.");
        EditText nodes = Ui.field(a, "192.168.1.23:24200", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_MULTI_LINE | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        nodes.setText(Engine.extraNodes(a).replace(" ", "\n"));
        nodes.setMinLines(2);
        a.spaced(x, nodes, 8);
        Button save = a.button("Save", false);
        a.spaced(x, save, 10);
        save.setOnClickListener(v -> {
            String err = Engine.saveExtraNodes(a, nodes.getText().toString());
            if (err != null) { a.toast(err); return; }
            EngineService.restart(a);
            a.toast("Saved. The node starts again and connects to them.");
        });

        LinearLayout c = a.panel(root, "Connected nodes");
        peerList = new LinearLayout(a);
        peerList.setOrientation(LinearLayout.VERTICAL);
        c.addView(peerList);
        drawHome();
        tick();
    }

    private void drawHome() {
        String ip = Engine.wifiAddress();
        homeView.setText("For people outside your home, your router has to send port " + Engine.port(a) + " to this phone"
                + (ip == null ? "." : " (" + ip + ").") + " On the same Wi-Fi, others can add " + (ip == null ? "its address" : ip + ":" + Engine.port(a)) + " as an extra node.");
    }

    private void editPort() {
        LinearLayout box = new LinearLayout(a);
        box.setPadding(a.dp(22), a.dp(8), a.dp(22), 0);
        EditText e = Ui.field(a, "24200", InputType.TYPE_CLASS_NUMBER);
        e.setText(String.valueOf(Engine.port(a)));
        box.addView(e, new LinearLayout.LayoutParams(-1, -2));
        new AlertDialog.Builder(a).setTitle("The node's port")
                .setMessage("Only change it when another phone in your home uses " + Engine.P2P_PORT + " already.")
                .setView(box).setNegativeButton("Cancel", null)
                .setPositiveButton("Save", (d, w) -> {
                    String err = Engine.savePort(a, e.getText().toString());
                    if (err != null) { a.toast(err); return; }
                    if (Engine.listen(a)) EngineService.restart(a);
                    drawHome();
                }).show();
    }

    private void pollNode() {
        try {
            JSONObject chain = (JSONObject) Engine.rpc(a, "getblockchaininfo", null), net = (JSONObject) Engine.rpc(a, "getnetworkinfo", null);
            JSONArray peers = (JSONArray) Engine.rpc(a, "getpeerinfo", null);
            ui("node", () -> {
                long b = chain.optLong("blocks"), h = chain.optLong("headers");
                blockView.setText(String.format(Locale.US, "Block %,d", b));
                blockView.setTextColor(Ui.GOLD);
                int in = net.optInt("connections_in"), out = net.optInt("connections_out");
                boolean good = in + out > 0 && h <= b;
                syncView.setText(in + out == 0 ? "Looking for the DBNC network…" : h > b ? String.format(Locale.US, "Catching up to %,d", h) : "Up to date");
                syncView.setTextColor(good ? Ui.GOOD : Ui.TEXT);
                peersView.setText(in > 0 ? out + " out, " + in + " in" : String.valueOf(out));
                sizeView.setText(Math.max(1, Math.round(chain.optDouble("size_on_disk") / 1e6)) + " MB");
                versionView.setText(net.optString("subversion").replaceAll("[^0-9.]", ""));
                peerList.removeAllViews();
                if (peers.length() == 0) peerList.addView(a.text("None right now.", 14, Ui.MUTED, false));
                for (int i = 0; i < peers.length(); i++) {
                    JSONObject p = peers.optJSONObject(i);
                    TextView t = a.text(p.optString("addr") + "  ·  " + p.optString("subver").replaceAll("[^0-9.]", "") + (p.optBoolean("inbound") ? "  ·  came to you" : ""), 14, Ui.BRIGHT, false);
                    t.setPadding(0, a.dp(4), 0, a.dp(4));
                    peerList.addView(t);
                }
            });
        } catch (Exception e) {
            ui("node", () -> {
                String last = EngineService.lastExit;
                boolean down = last != null && !"running".equals(EngineService.state);
                blockView.setText("Starting…");
                blockView.setTextColor(Ui.MUTED);
                syncView.setText(down ? last : "");
                syncView.setTextColor(Ui.BAD);
            });
        }
    }

    // ---- links ----------------------------------------------------------------------------------------

    private void links() {
        LinearLayout root = a.page("links", "Everything about DBNC");
        LinearLayout d = a.panel(root, "Dabn Coin");
        link(d, "Website", "What Dabn Coin is, its rules and the news", Engine.SITE);
        link(d, "Explorer", "Look up any block, payment or address", Engine.EXPLORER);
        link(d, "DBNC Shop", "Things you can buy with DBNC", Engine.SITE + "shop/");
        LinearLayout h = a.panel(root, "Learn and get help");
        link(h, "Newest downloads", "Everything for Windows, Android and Linux", Engine.SITE + "#download");
        link(h, "Run a node", "Why it helps, and how", Engine.SITE + "#node");
        link(h, "Mining guide", "How mining works, and what it costs you", Engine.SITE + "#mine");
        link(h, "Source code", "Everything is open: read it, check it, build it", Engine.SOURCE);
        link(h, "Report a problem", "On GitHub. Never share your 12 words or PIN", Engine.SOURCE + "/issues");
        TextView foot = a.text("DBNC All In One v" + BuildConfig.VERSION_NAME + " · Dabns Domain", 13, Ui.MUTED, false);
        foot.setGravity(Gravity.CENTER);
        a.spaced(root, foot, 16);
    }

    private void link(LinearLayout parent, String title, String what, String url) {
        LinearLayout r = new LinearLayout(a);
        r.setOrientation(LinearLayout.VERTICAL);
        r.setPadding(0, a.dp(9), 0, a.dp(9));
        r.addView(a.text(title, 17, Ui.BRIGHT, true));
        r.addView(a.text(what, 14, Ui.TEXT, false));
        r.setClickable(true);
        r.setFocusable(true);
        r.setOnClickListener(v -> {
            try {
                a.startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(url)));
            } catch (Exception e) {
                a.toast("No browser is set up on this phone.");
            }
        });
        if (parent.getChildCount() > 1) {
            View line = new View(a);
            line.setBackgroundColor(Ui.EDGE);
            parent.addView(line, new LinearLayout.LayoutParams(-1, 1));
        }
        parent.addView(r);
    }
}
