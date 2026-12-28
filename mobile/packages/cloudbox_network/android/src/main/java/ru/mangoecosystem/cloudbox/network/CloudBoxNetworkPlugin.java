package ru.mangoecosystem.cloudbox.network;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkInfo;
import android.os.Build;
import androidx.annotation.NonNull;
import java.util.HashMap;
import java.util.Map;
import io.flutter.embedding.engine.plugins.FlutterPlugin;
import io.flutter.plugin.common.MethodCall;
import io.flutter.plugin.common.MethodChannel;

/** Network metadata only: no SIM identifiers, location or phone permission. */
public final class CloudBoxNetworkPlugin implements FlutterPlugin, MethodChannel.MethodCallHandler {
    private MethodChannel channel;
    private ConnectivityManager manager;

    @Override public void onAttachedToEngine(@NonNull FlutterPluginBinding binding) {
        manager = (ConnectivityManager) binding.getApplicationContext().getSystemService(Context.CONNECTIVITY_SERVICE);
        channel = new MethodChannel(binding.getBinaryMessenger(), "cloudbox/network-policy");
        channel.setMethodCallHandler(this);
    }

    @Override public void onMethodCall(@NonNull MethodCall call, @NonNull MethodChannel.Result result) {
        if (!call.method.equals("snapshot")) { result.notImplemented(); return; }
        try {
            Network network = manager.getActiveNetwork();
            NetworkCapabilities caps = network == null ? null : manager.getNetworkCapabilities(network);
            Map<String, Object> value = new HashMap<>();
            boolean connected = caps != null && caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                && caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED);
            boolean wifi = caps != null && (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                || caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET));
            boolean cellular = caps != null && caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR);
            Boolean roaming = null;
            if (wifi && !cellular) roaming = false;
            else if (cellular && Build.VERSION.SDK_INT >= 28)
                roaming = !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_ROAMING);
            else if (cellular) {
                NetworkInfo info = manager.getActiveNetworkInfo();
                if (info != null && info.getType() == ConnectivityManager.TYPE_MOBILE) roaming = info.isRoaming();
            }
            value.put("connected", connected);
            value.put("wifi", wifi && !cellular);
            value.put("roaming", roaming); // Unknown VPN/transport fails closed unless user permits roaming.
            result.success(value);
        } catch (RuntimeException error) {
            result.error("network_state", "Network state unavailable", null);
        }
    }

    @Override public void onDetachedFromEngine(@NonNull FlutterPluginBinding binding) {
        channel.setMethodCallHandler(null);
        channel = null;
        manager = null;
    }
}
