package com.example.sample;

import android.app.Activity;
import android.os.Bundle;
import android.util.Log;
import android.widget.LinearLayout;
import android.widget.TextView;

/** Starts its trackers the way their makers say, and fetches one page of its own. */
public class Main extends Activity {
    interface Step { void run() throws Exception; }

    private void step(String what, Step s) {
        try { s.run(); Log.i("SAMPLE", what + " started"); } catch (Throwable t) { Log.w("SAMPLE", what, t); }
    }

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        LinearLayout all = new LinearLayout(this);
        all.setOrientation(LinearLayout.VERTICAL);
        all.setPadding(40, 200, 40, 40);
        TextView own = new TextView(this);
        own.setText("Its own page: waiting");
        all.addView(own);
        setContentView(all);
        step("admob", () -> {
            com.google.android.gms.ads.MobileAds.initialize(this, s -> Log.i("SAMPLE", "admob ready"));
            com.google.android.gms.ads.AdView v = new com.google.android.gms.ads.AdView(this);
            v.setAdSize(com.google.android.gms.ads.AdSize.BANNER);
            v.setAdUnitId("ca-app-pub-3940256099942544/9214589741");
            all.addView(v);
            v.loadAd(new com.google.android.gms.ads.AdRequest.Builder().build());
        });
        step("firebase", () -> {
            com.google.firebase.FirebaseApp.initializeApp(this, new com.google.firebase.FirebaseOptions.Builder()
                    .setApplicationId("1:123456789012:android:0123456789abcdef").setApiKey("AIzaSyA-0000000000000000000000000000000").setProjectId("sample-0000").build());
            com.google.firebase.analytics.FirebaseAnalytics.getInstance(this).logEvent("opened", null);
        });
        step("facebook", () -> {
            com.facebook.FacebookSdk.setApplicationId("1234567890");
            com.facebook.FacebookSdk.setClientToken("0123456789abcdef0123456789abcdef");
            com.facebook.FacebookSdk.sdkInitialize(getApplicationContext());
            com.facebook.appevents.AppEventsLogger l = com.facebook.appevents.AppEventsLogger.newLogger(this);
            l.logEvent("opened");
            l.flush();
        });
        step("adjust", () -> com.adjust.sdk.Adjust.initSdk(new com.adjust.sdk.AdjustConfig(this, "2fm9gkqubvpc", com.adjust.sdk.AdjustConfig.ENVIRONMENT_SANDBOX)));
        step("appsflyer", () -> {
            com.appsflyer.AppsFlyerLib.getInstance().init("0123456789abcdefghijkl", null, this);
            com.appsflyer.AppsFlyerLib.getInstance().start(this);
        });
        step("unity", () -> com.unity3d.ads.UnityAds.initialize(this, "14851", true, null));
        new okhttp3.OkHttpClient().newCall(new okhttp3.Request.Builder().url("https://example.com/").build()).enqueue(new okhttp3.Callback() {
            @Override public void onFailure(okhttp3.Call c, java.io.IOException e) { say("failed: " + e); }
            @Override public void onResponse(okhttp3.Call c, okhttp3.Response r) { say("answered " + r.code()); r.close(); }
            private void say(String s) { Log.i("SAMPLE", "own page " + s); runOnUiThread(() -> own.setText("Its own page: " + s)); }
        });
    }
}
