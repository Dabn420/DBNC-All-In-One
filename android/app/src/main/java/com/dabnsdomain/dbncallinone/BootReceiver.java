package com.dabnsdomain.dbncallinone;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** Starts the node when the phone turns on, or after an update, if it's meant to keep running. */
public class BootReceiver extends BroadcastReceiver {
    @Override public void onReceive(Context ctx, Intent intent) {
        String a = intent.getAction();
        if ((Intent.ACTION_BOOT_COMPLETED.equals(a) || Intent.ACTION_MY_PACKAGE_REPLACED.equals(a)) && Engine.wanted(ctx)) {
            EngineService.apply(ctx);
        }
    }
}
