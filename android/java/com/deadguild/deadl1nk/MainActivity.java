package com.deadguild.deadl1nk;

import android.app.NativeActivity;
import android.net.wifi.WifiManager;
import android.os.Bundle;

// The phone's own window is drawn natively (the decks, by egui + wgpu). The
// multicast lock is what lets the app hear the Pro DJ Link's UDP announce and
// beat broadcasts; the wifi lock keeps the radio awake while it listens.
public class MainActivity extends NativeActivity {
    private WifiManager.MulticastLock multicast;
    private WifiManager.WifiLock wifi;

    static {
        System.loadLibrary("deadl1nk");
    }

    @Override
    protected void onCreate(Bundle state) {
        WifiManager manager = getApplicationContext().getSystemService(WifiManager.class);
        multicast = manager.createMulticastLock("deadl1nk");
        multicast.acquire();
        wifi = manager.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "deadl1nk");
        wifi.acquire();
        super.onCreate(state);
    }

    @Override
    protected void onDestroy() {
        if (wifi != null) {
            wifi.release();
        }
        if (multicast != null) {
            multicast.release();
        }
        super.onDestroy();
    }
}
