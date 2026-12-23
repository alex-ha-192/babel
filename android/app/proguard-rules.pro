# Release builds keep no verbose or debug logging (A-12).
-assumenosideeffects class android.util.Log {
    public static int v(...);
    public static int d(...);
    public static int i(...);
}
