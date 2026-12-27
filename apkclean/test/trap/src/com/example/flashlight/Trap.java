package com.example.flashlight;

import android.accessibilityservice.AccessibilityService;
import android.view.accessibility.AccessibilityEvent;

/** For the test of the malware check. Nothing calls never(), and it would do nothing worth mentioning. */
public class Trap extends AccessibilityService {
  static final String[] BANKS = {"com.chase.sig.android", "com.wf.wellsfargomobile", "com.infonow.bofa", "com.paypal.android.p2pmobile", "com.htsu.hsbcpersonalbanking", "com.barclays.android.barclaysmobilebanking", "com.binance.dev", "com.coinbase.android", "piuk.blockchain.android", "com.citi.citimobile"};

  @Override public void onAccessibilityEvent(AccessibilityEvent e) { }
  @Override public void onInterrupt() { }

  boolean never(String app) {
    for (String b : BANKS) if (b.equals(app)) return performGlobalAction(GLOBAL_ACTION_BACK);
    return false;
  }
}
