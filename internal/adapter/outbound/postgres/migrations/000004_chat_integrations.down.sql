-- Reverse of 000004: remove the chat_integrations grant.
UPDATE public.plans SET feature_set = feature_set - 'chat_integrations';
