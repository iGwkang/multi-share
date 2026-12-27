import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';

/// 应用语义色彩扩展，确保深浅主题下卡片层级、描边、文字对比度与状态色统一可控。
@immutable
class AppColors extends ThemeExtension<AppColors> {
  final Color canvas;
  final Color sidebar;
  final Color surface;
  final Color surfaceElevated;
  final Color surfaceRecessed;
  final Color border;
  final Color borderStrong;
  final Color textPrimary;
  final Color textSecondary;
  final Color textMuted;
  final Color primary;
  final Color accent;
  final Color success;
  final Color successSoft;
  final Color successText;
  final Color warning;
  final Color warningSoft;
  final Color warningText;
  final Color danger;
  final Color dangerSoft;
  final Color dangerText;
  final Color e2ee;
  final Color e2eeSoft;
  final Color e2eeText;

  const AppColors({
    required this.canvas,
    required this.sidebar,
    required this.surface,
    required this.surfaceElevated,
    required this.surfaceRecessed,
    required this.border,
    required this.borderStrong,
    required this.textPrimary,
    required this.textSecondary,
    required this.textMuted,
    required this.primary,
    required this.accent,
    required this.success,
    required this.successSoft,
    required this.successText,
    required this.warning,
    required this.warningSoft,
    required this.warningText,
    required this.danger,
    required this.dangerSoft,
    required this.dangerText,
    required this.e2ee,
    required this.e2eeSoft,
    required this.e2eeText,
  });

  static const dark = AppColors(
    canvas: Color(0xFF0B0F17),
    sidebar: Color(0xFF0F1522),
    surface: Color(0xFF141C2B),
    surfaceElevated: Color(0xFF1B263B),
    surfaceRecessed: Color(0xFF0C121E),
    border: Color(0xFF223047),
    borderStrong: Color(0xFF334663),
    textPrimary: Color(0xFFF1F5F9),
    textSecondary: Color(0xFF94A3B8),
    textMuted: Color(0xFF64748B),
    primary: Color(0xFF2563EB),
    accent: Color(0xFF38BDF8),
    success: Color(0xFF10B981),
    successSoft: Color(0x2610B981),
    successText: Color(0xFF6EE7B7),
    warning: Color(0xFFF59E0B),
    warningSoft: Color(0x26F59E0B),
    warningText: Color(0xFFFCD34D),
    danger: Color(0xFFF43F5E),
    dangerSoft: Color(0x26F43F5E),
    dangerText: Color(0xFFFDA4AF),
    e2ee: Color(0xFF818CF8),
    e2eeSoft: Color(0x2B818CF8),
    e2eeText: Color(0xFFC7D2FE),
  );

  static const light = AppColors(
    canvas: Color(0xFFF4F6FA),
    sidebar: Color(0xFFECEFF6),
    surface: Color(0xFFFFFFFF),
    surfaceElevated: Color(0xFFF8FAFC),
    surfaceRecessed: Color(0xFFF1F5F9),
    border: Color(0xFFDDE4F0),
    borderStrong: Color(0xFFC2CEE0),
    textPrimary: Color(0xFF0F172A),
    textSecondary: Color(0xFF475569),
    textMuted: Color(0xFF64748B),
    primary: Color(0xFF2563EB),
    accent: Color(0xFF0284C7),
    success: Color(0xFF059669),
    successSoft: Color(0x1F059669),
    successText: Color(0xFF047857),
    warning: Color(0xFFD97706),
    warningSoft: Color(0x1FD97706),
    warningText: Color(0xFFB45309),
    danger: Color(0xFFE11D48),
    dangerSoft: Color(0x1FE11D48),
    dangerText: Color(0xFFBE123C),
    e2ee: Color(0xFF4F46E5),
    e2eeSoft: Color(0x1F4F46E5),
    e2eeText: Color(0xFF4338CA),
  );

  static AppColors of(BuildContext context) {
    final ext = Theme.of(context).extension<AppColors>();
    if (ext != null) return ext;
    return Theme.of(context).brightness == Brightness.dark ? dark : light;
  }

  @override
  AppColors copyWith({
    Color? canvas,
    Color? sidebar,
    Color? surface,
    Color? surfaceElevated,
    Color? surfaceRecessed,
    Color? border,
    Color? borderStrong,
    Color? textPrimary,
    Color? textSecondary,
    Color? textMuted,
    Color? primary,
    Color? accent,
    Color? success,
    Color? successSoft,
    Color? successText,
    Color? warning,
    Color? warningSoft,
    Color? warningText,
    Color? danger,
    Color? dangerSoft,
    Color? dangerText,
    Color? e2ee,
    Color? e2eeSoft,
    Color? e2eeText,
  }) {
    return AppColors(
      canvas: canvas ?? this.canvas,
      sidebar: sidebar ?? this.sidebar,
      surface: surface ?? this.surface,
      surfaceElevated: surfaceElevated ?? this.surfaceElevated,
      surfaceRecessed: surfaceRecessed ?? this.surfaceRecessed,
      border: border ?? this.border,
      borderStrong: borderStrong ?? this.borderStrong,
      textPrimary: textPrimary ?? this.textPrimary,
      textSecondary: textSecondary ?? this.textSecondary,
      textMuted: textMuted ?? this.textMuted,
      primary: primary ?? this.primary,
      accent: accent ?? this.accent,
      success: success ?? this.success,
      successSoft: successSoft ?? this.successSoft,
      successText: successText ?? this.successText,
      warning: warning ?? this.warning,
      warningSoft: warningSoft ?? this.warningSoft,
      warningText: warningText ?? this.warningText,
      danger: danger ?? this.danger,
      dangerSoft: dangerSoft ?? this.dangerSoft,
      dangerText: dangerText ?? this.dangerText,
      e2ee: e2ee ?? this.e2ee,
      e2eeSoft: e2eeSoft ?? this.e2eeSoft,
      e2eeText: e2eeText ?? this.e2eeText,
    );
  }

  @override
  AppColors lerp(ThemeExtension<AppColors>? other, double t) {
    if (other is! AppColors) return this;
    return AppColors(
      canvas: Color.lerp(canvas, other.canvas, t)!,
      sidebar: Color.lerp(sidebar, other.sidebar, t)!,
      surface: Color.lerp(surface, other.surface, t)!,
      surfaceElevated: Color.lerp(surfaceElevated, other.surfaceElevated, t)!,
      surfaceRecessed: Color.lerp(surfaceRecessed, other.surfaceRecessed, t)!,
      border: Color.lerp(border, other.border, t)!,
      borderStrong: Color.lerp(borderStrong, other.borderStrong, t)!,
      textPrimary: Color.lerp(textPrimary, other.textPrimary, t)!,
      textSecondary: Color.lerp(textSecondary, other.textSecondary, t)!,
      textMuted: Color.lerp(textMuted, other.textMuted, t)!,
      primary: Color.lerp(primary, other.primary, t)!,
      accent: Color.lerp(accent, other.accent, t)!,
      success: Color.lerp(success, other.success, t)!,
      successSoft: Color.lerp(successSoft, other.successSoft, t)!,
      successText: Color.lerp(successText, other.successText, t)!,
      warning: Color.lerp(warning, other.warning, t)!,
      warningSoft: Color.lerp(warningSoft, other.warningSoft, t)!,
      warningText: Color.lerp(warningText, other.warningText, t)!,
      danger: Color.lerp(danger, other.danger, t)!,
      dangerSoft: Color.lerp(dangerSoft, other.dangerSoft, t)!,
      dangerText: Color.lerp(dangerText, other.dangerText, t)!,
      e2ee: Color.lerp(e2ee, other.e2ee, t)!,
      e2eeSoft: Color.lerp(e2eeSoft, other.e2eeSoft, t)!,
      e2eeText: Color.lerp(e2eeText, other.e2eeText, t)!,
    );
  }
}

/// 跨平台中文/拉丁混排与等宽排版工具（避免 Windows 下回退到模糊宋体）。
class AppTypography {
  static String? get primaryFontFamily {
    if (kIsWeb) return null;
    if (Platform.isWindows) return 'Segoe UI';
    if (Platform.isMacOS || Platform.isIOS) return '.AppleSystemUIFont';
    if (Platform.isLinux) return 'Noto Sans CJK SC';
    return null;
  }

  static List<String> get fontFallback {
    if (kIsWeb) {
      return const ['PingFang SC', 'Microsoft YaHei UI', 'Noto Sans SC', 'sans-serif'];
    }
    if (Platform.isWindows) {
      return const ['Microsoft YaHei UI', 'Microsoft YaHei', 'Noto Sans CJK SC', 'PingFang SC'];
    }
    if (Platform.isMacOS || Platform.isIOS) {
      return const ['PingFang SC', 'Hiragino Sans GB', 'Helvetica Neue'];
    }
    if (Platform.isLinux) {
      return const ['Inter', 'Ubuntu', 'Cantarell', 'Source Han Sans CN', 'WenQuanYi Micro Hei', 'DejaVu Sans'];
    }
    return const ['Noto Sans CJK SC', 'PingFang SC', 'Microsoft YaHei UI'];
  }

  static TextStyle mono(
    BuildContext context, {
    double fontSize = 12.5,
    Color? color,
    FontWeight fontWeight = FontWeight.w400,
    double height = 1.5,
  }) {
    final c = AppColors.of(context);
    return TextStyle(
      fontFamily: (!kIsWeb && Platform.isWindows) ? 'Cascadia Mono' : 'JetBrains Mono',
      fontFamilyFallback: const ['Consolas', 'SF Mono', 'Menlo', 'Fira Code', 'monospace', 'Microsoft YaHei UI'],
      fontSize: fontSize,
      fontWeight: fontWeight,
      height: height,
      color: color ?? c.textPrimary,
      fontFeatures: const [FontFeature.tabularFigures()],
    );
  }

  static TextStyle tabular(TextStyle base) {
    return base.copyWith(fontFeatures: const [FontFeature.tabularFigures()]);
  }

  static TextTheme buildTextTheme(AppColors c) {
    final family = primaryFontFamily;
    final fallback = fontFallback;
    TextStyle base(double size, FontWeight weight, double height, Color color, {double? letterSpacing}) {
      return TextStyle(
        fontFamily: family,
        fontFamilyFallback: fallback,
        fontSize: size,
        fontWeight: weight,
        height: height,
        color: color,
        letterSpacing: letterSpacing,
      );
    }

    return TextTheme(
      headlineLarge: base(24, FontWeight.w600, 1.3, c.textPrimary, letterSpacing: -0.4),
      headlineMedium: base(20, FontWeight.w600, 1.32, c.textPrimary, letterSpacing: -0.3),
      headlineSmall: base(18, FontWeight.w600, 1.35, c.textPrimary, letterSpacing: -0.2),
      titleLarge: base(17, FontWeight.w600, 1.38, c.textPrimary, letterSpacing: -0.15),
      titleMedium: base(15, FontWeight.w600, 1.4, c.textPrimary),
      titleSmall: base(13.5, FontWeight.w600, 1.4, c.textPrimary),
      bodyLarge: base(14.5, FontWeight.w400, 1.52, c.textPrimary),
      bodyMedium: base(13.5, FontWeight.w400, 1.5, c.textPrimary),
      bodySmall: base(12.5, FontWeight.w400, 1.45, c.textSecondary),
      labelLarge: base(13.5, FontWeight.w500, 1.35, c.textPrimary),
      labelMedium: base(12.5, FontWeight.w500, 1.35, c.textSecondary),
      labelSmall: base(11.5, FontWeight.w500, 1.3, c.textMuted),
    );
  }
}

/// 统一构建深色 / 浅色 Material 3 主题。
class AppTheme {
  static ThemeData dark() => _build(Brightness.dark, AppColors.dark);

  static ThemeData light() => _build(Brightness.light, AppColors.light);

  static ThemeData _build(Brightness brightness, AppColors c) {
    final isDark = brightness == Brightness.dark;
    final colorScheme = ColorScheme(
      brightness: brightness,
      primary: c.primary,
      onPrimary: Colors.white,
      primaryContainer: isDark ? const Color(0xFF1A2D4F) : const Color(0xFFDBEAFE),
      onPrimaryContainer: isDark ? const Color(0xFFBFDBFE) : const Color(0xFF1E3A8A),
      secondary: c.accent,
      onSecondary: isDark ? const Color(0xFF082F49) : Colors.white,
      secondaryContainer: isDark ? const Color(0xFF17263C) : const Color(0xFFE0F2FE),
      onSecondaryContainer: isDark ? const Color(0xFFBAE6FD) : const Color(0xFF075985),
      tertiary: c.success,
      onTertiary: Colors.white,
      error: c.danger,
      onError: Colors.white,
      surface: c.surface,
      onSurface: c.textPrimary,
      onSurfaceVariant: c.textSecondary,
      outline: c.borderStrong,
      outlineVariant: c.border,
      shadow: Colors.black,
      scrim: Colors.black,
      inverseSurface: isDark ? const Color(0xFFF1F5F9) : const Color(0xFF1E293B),
      onInverseSurface: isDark ? const Color(0xFF0F172A) : const Color(0xFFF8FAFC),
      inversePrimary: const Color(0xFF93C5FD),
      surfaceContainerLowest: c.surfaceRecessed,
      surfaceContainerLow: c.sidebar,
      surfaceContainer: c.surface,
      surfaceContainerHigh: c.surfaceElevated,
      surfaceContainerHighest: c.surfaceElevated,
    );

    final textTheme = AppTypography.buildTextTheme(c);

    return ThemeData(
      useMaterial3: true,
      brightness: brightness,
      colorScheme: colorScheme,
      fontFamily: AppTypography.primaryFontFamily,
      fontFamilyFallback: AppTypography.fontFallback,
      textTheme: textTheme,
      scaffoldBackgroundColor: c.canvas,
      canvasColor: c.canvas,
      dividerColor: c.border,
      extensions: [c],
      appBarTheme: AppBarTheme(
        backgroundColor: c.sidebar,
        foregroundColor: c.textPrimary,
        surfaceTintColor: Colors.transparent,
        elevation: 0,
        scrolledUnderElevation: 0,
        titleTextStyle: textTheme.titleLarge,
        shape: Border(bottom: BorderSide(color: c.border)),
      ),
      cardTheme: CardThemeData(
        color: c.surface,
        surfaceTintColor: Colors.transparent,
        elevation: 0,
        margin: EdgeInsets.zero,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(14),
          side: BorderSide(color: c.border),
        ),
      ),
      dialogTheme: DialogThemeData(
        backgroundColor: c.surface,
        surfaceTintColor: Colors.transparent,
        elevation: 12,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(16),
          side: BorderSide(color: c.borderStrong),
        ),
        titleTextStyle: textTheme.titleLarge,
        contentTextStyle: textTheme.bodyMedium,
      ),
      inputDecorationTheme: InputDecorationTheme(
        filled: true,
        fillColor: c.surfaceRecessed,
        isDense: true,
        contentPadding: const EdgeInsets.symmetric(horizontal: 13, vertical: 12),
        hintStyle: textTheme.bodyMedium?.copyWith(color: c.textMuted),
        labelStyle: textTheme.bodySmall?.copyWith(color: c.textSecondary),
        floatingLabelStyle: textTheme.labelMedium?.copyWith(color: c.accent),
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: BorderSide(color: c.borderStrong),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: BorderSide(color: c.borderStrong),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: BorderSide(color: c.accent, width: 1.6),
        ),
        errorBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: BorderSide(color: c.danger),
        ),
      ),
      filledButtonTheme: FilledButtonThemeData(
        style: FilledButton.styleFrom(
          backgroundColor: c.primary,
          foregroundColor: Colors.white,
          minimumSize: const Size(0, 38),
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
          textStyle: textTheme.labelLarge?.copyWith(fontWeight: FontWeight.w500),
        ),
      ),
      outlinedButtonTheme: OutlinedButtonThemeData(
        style: OutlinedButton.styleFrom(
          foregroundColor: c.textPrimary,
          side: BorderSide(color: c.borderStrong),
          minimumSize: const Size(0, 38),
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
          textStyle: textTheme.labelLarge?.copyWith(fontWeight: FontWeight.w500),
        ),
      ),
      textButtonTheme: TextButtonThemeData(
        style: TextButton.styleFrom(
          foregroundColor: c.accent,
          minimumSize: const Size(0, 36),
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(8)),
          textStyle: textTheme.labelLarge?.copyWith(fontWeight: FontWeight.w500),
        ),
      ),
      iconButtonTheme: IconButtonThemeData(
        style: IconButton.styleFrom(
          foregroundColor: c.textSecondary,
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(9)),
        ),
      ),
      chipTheme: ChipThemeData(
        backgroundColor: c.surfaceRecessed,
        selectedColor: colorScheme.primaryContainer,
        side: BorderSide(color: c.border),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(8)),
        labelStyle: textTheme.labelMedium?.copyWith(color: c.textPrimary),
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
      ),
      segmentedButtonTheme: SegmentedButtonThemeData(
        style: ButtonStyle(
          shape: WidgetStatePropertyAll(
            RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
          ),
          side: WidgetStatePropertyAll(BorderSide(color: c.borderStrong)),
          textStyle: WidgetStatePropertyAll(textTheme.labelLarge),
        ),
      ),
      switchTheme: SwitchThemeData(
        thumbColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) return Colors.white;
          return c.textSecondary;
        }),
        trackColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) return c.success;
          return c.surfaceRecessed;
        }),
        trackOutlineColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) return Colors.transparent;
          return c.borderStrong;
        }),
      ),
      dividerTheme: DividerThemeData(
        color: c.border,
        thickness: 1,
        space: 1,
      ),
      snackBarTheme: SnackBarThemeData(
        behavior: SnackBarBehavior.floating,
        backgroundColor: c.surfaceElevated,
        contentTextStyle: textTheme.bodyMedium?.copyWith(color: c.textPrimary),
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(10),
          side: BorderSide(color: c.borderStrong),
        ),
      ),
      navigationBarTheme: NavigationBarThemeData(
        backgroundColor: c.sidebar,
        surfaceTintColor: Colors.transparent,
        indicatorColor: colorScheme.primaryContainer,
        labelTextStyle: WidgetStateProperty.resolveWith((states) {
          final active = states.contains(WidgetState.selected);
          return textTheme.labelSmall?.copyWith(
            color: active ? c.textPrimary : c.textSecondary,
            fontWeight: active ? FontWeight.w600 : FontWeight.w500,
          );
        }),
      ),
      navigationRailTheme: NavigationRailThemeData(
        backgroundColor: c.sidebar,
        indicatorColor: colorScheme.primaryContainer,
        selectedIconTheme: IconThemeData(color: colorScheme.onPrimaryContainer),
        unselectedIconTheme: IconThemeData(color: c.textSecondary),
        selectedLabelTextStyle: textTheme.labelSmall?.copyWith(
          color: c.textPrimary,
          fontWeight: FontWeight.w600,
        ),
        unselectedLabelTextStyle: textTheme.labelSmall?.copyWith(color: c.textSecondary),
      ),
      dropdownMenuTheme: DropdownMenuThemeData(
        menuStyle: MenuStyle(
          backgroundColor: WidgetStatePropertyAll(c.surfaceElevated),
          surfaceTintColor: const WidgetStatePropertyAll(Colors.transparent),
        ),
      ),
      tooltipTheme: TooltipThemeData(
        decoration: BoxDecoration(
          color: c.surfaceElevated,
          borderRadius: BorderRadius.circular(7),
          border: Border.all(color: c.borderStrong),
        ),
        textStyle: textTheme.labelSmall?.copyWith(color: c.textPrimary),
      ),
    );
  }
}
