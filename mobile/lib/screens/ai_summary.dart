import 'package:flutter/material.dart';
import '../api.dart';

class AiSummaryScreen extends StatefulWidget {
  const AiSummaryScreen({super.key,required this.api,required this.node});
  final CloudBoxApi api;
  final Node node;
  @override
  State<AiSummaryScreen> createState()=>_AiSummaryState();
}
class _AiSummaryState extends State<AiSummaryScreen> {
  bool busy=false;
  bool consent=false;
  Map<String,dynamic>? result;
  String? error;
  Future<void> generate() async {
    if(busy || !consent)return;
    setState((){busy=true;error=null;});
    try {final value=await widget.api.aiSummary(widget.node.id, consent: consent);if(mounted)setState(()=>result=value);}
    catch(e){if(mounted)setState(()=>error=e.toString());}
    finally{if(mounted)setState((){busy=false;consent=false;});}
  }
  @override
  Widget build(BuildContext context)=>Scaffold(
    appBar:AppBar(title:const Text('ИИ-пересказ')),
    body:SafeArea(child:ListView(padding:const EdgeInsets.all(20),children:[
      Text(widget.node.name,style:Theme.of(context).textTheme.titleLarge),
      const SizedBox(height:16),
      const Text('Текст выбранной версии будет отправлен настроенному провайдеру. Файл не изменится. Ответ может содержать ошибки.'),
      const SizedBox(height:16),
      CheckboxListTile(
        value: consent,
        contentPadding: EdgeInsets.zero,
        title: const Text('Разрешаю один раз передать текст моего документа провайдеру ИИ'),
        onChanged: busy ? null : (value) => setState(() => consent = value ?? false),
      ),
      FilledButton(onPressed:busy || !consent ? null : generate,child:Text(busy?'Готовим пересказ…':'Отправить документ и пересказать')),
      if(busy)const LinearProgressIndicator(),
      if(error!=null)Padding(padding:const EdgeInsets.symmetric(vertical:16),child:Text(error!,style:TextStyle(color:Theme.of(context).colorScheme.error))),
      if(result!=null)...[
        const SizedBox(height:24),SelectableText(result!['text'] as String? ?? ''),
        const Divider(),Text('Источник: ${result!['source']['name']}'),
        SelectableText('Версия: ${result!['source']['version_id']}'),
        if(result!['partial']==true)const Padding(padding:EdgeInsets.only(top:16),child:Text('Обработан ограниченный извлечённый фрагмент. Полнота документа не подтверждена.')),
      ],
    ])),
  );
}
