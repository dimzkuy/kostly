import React from 'react';
import { ActivityIndicator, Modal, Pressable, StyleSheet, Text, View } from 'react-native';

import { AppIcon } from '@/components/ui/app-icon';
import { Palette } from '@/constants/theme';

interface ConfirmDialogProps {
  visible: boolean;
  title: string;
  message: string;
  confirmLabel?: string;
  cancelLabel?: string;
  destructive?: boolean;
  isLoading?: boolean;
  error?: string | null;
  onConfirm: () => void;
  onCancel: () => void;
}

export function ConfirmDialog({
  visible,
  title,
  message,
  confirmLabel = 'Konfirmasi',
  cancelLabel = 'Batal',
  destructive = false,
  isLoading = false,
  error = null,
  onConfirm,
  onCancel,
}: ConfirmDialogProps) {
  return (
    <Modal
      transparent
      visible={visible}
      animationType="fade"
      onRequestClose={() => {
        if (!isLoading) onCancel();
      }}>
      <Pressable
        style={styles.backdrop}
        onPress={() => {
          if (!isLoading) onCancel();
        }}>
        <Pressable style={styles.dialog} onPress={() => {}}>
          <Text style={styles.title}>{title}</Text>
          <Text style={styles.message}>{message}</Text>
          {error ? (
            <View style={styles.errorBox}>
              <AppIcon name="error" size={16} color={Palette.semantic.danger600} />
              <Text style={styles.errorText}>{error}</Text>
            </View>
          ) : null}
          <View style={styles.actions}>
            <Pressable
              disabled={isLoading}
              onPress={onCancel}
              style={({ pressed }) => [
                styles.cancelBtn,
                (pressed || isLoading) && styles.pressed,
              ]}>
              <Text style={styles.cancelText}>{cancelLabel}</Text>
            </Pressable>
            <Pressable
              disabled={isLoading}
              onPress={onConfirm}
              style={({ pressed }) => [
                styles.confirmBtn,
                destructive && styles.destructiveBtn,
                (pressed || isLoading) && styles.pressed,
              ]}>
              {isLoading ? (
                <ActivityIndicator size="small" color="#FFFFFF" />
              ) : (
                <Text style={styles.confirmText}>{confirmLabel}</Text>
              )}
            </Pressable>
          </View>
        </Pressable>
      </Pressable>
    </Modal>
  );
}

export function ToastBanner({
  visible,
  message,
  type = 'success',
}: {
  visible: boolean;
  message: string;
  type?: 'success' | 'info' | 'danger';
}) {
  if (!visible) return null;

  const iconName =
    type === 'danger' ? 'error' : type === 'info' ? 'info' : 'check-circle';
  const iconColor =
    type === 'danger'
      ? Palette.semantic.danger600
      : type === 'info'
        ? Palette.primary[400]
        : '#4ADE80';

  return (
    <View style={styles.toastWrap} pointerEvents="none">
      <View style={styles.toastPill}>
        <AppIcon name={iconName} size={18} color={iconColor} />
        <Text style={styles.toastText}>{message}</Text>
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  backdrop: {
    flex: 1,
    backgroundColor: 'rgba(15, 23, 42, 0.45)',
    alignItems: 'center',
    justifyContent: 'center',
    padding: 24,
  },
  dialog: {
    width: '100%',
    maxWidth: 380,
    backgroundColor: Palette.neutral[0],
    borderRadius: 16,
    padding: 20,
    gap: 10,
    borderWidth: 1,
    borderColor: Palette.neutral[200],
  },
  title: {
    fontSize: 18,
    lineHeight: 24,
    fontFamily: 'Manrope_700Bold',
    fontWeight: '700',
    color: Palette.neutral[900],
  },
  message: {
    fontSize: 14,
    lineHeight: 20,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[600],
  },
  actions: {
    flexDirection: 'row',
    justifyContent: 'flex-end',
    gap: 10,
    marginTop: 8,
  },
  cancelBtn: {
    paddingHorizontal: 14,
    paddingVertical: 10,
    borderRadius: 10,
    backgroundColor: Palette.neutral[100],
  },
  cancelText: {
    fontSize: 13,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[700],
  },
  confirmBtn: {
    paddingHorizontal: 16,
    paddingVertical: 10,
    borderRadius: 10,
    backgroundColor: Palette.primary[600],
    minWidth: 88,
    alignItems: 'center',
    justifyContent: 'center',
  },
  errorBox: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 10,
    paddingVertical: 8,
    borderRadius: 10,
    backgroundColor: Palette.semantic.danger50,
    borderWidth: 1,
    borderColor: '#FECACA',
  },
  errorText: {
    flex: 1,
    fontSize: 12,
    lineHeight: 17,
    fontFamily: 'Inter_500Medium',
    color: Palette.semantic.danger600,
  },
  destructiveBtn: {
    backgroundColor: Palette.semantic.danger600,
  },
  confirmText: {
    fontSize: 13,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: '#FFFFFF',
  },
  pressed: {
    opacity: 0.8,
  },
  toastWrap: {
    position: 'absolute',
    bottom: 92,
    left: 16,
    right: 16,
    alignItems: 'center',
    zIndex: 60,
  },
  toastPill: {
    backgroundColor: Palette.neutral[900],
    paddingHorizontal: 16,
    paddingVertical: 12,
    borderRadius: 12,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    shadowColor: '#000',
    shadowOffset: { width: 0, height: 4 },
    shadowOpacity: 0.18,
    shadowRadius: 10,
    elevation: 6,
  },
  toastText: {
    fontSize: 13,
    fontFamily: 'Inter_500Medium',
    fontWeight: '500',
    color: '#FFFFFF',
    flexShrink: 1,
  },
});
